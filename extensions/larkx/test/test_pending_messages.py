"""Durability and retention of the incoming message queue."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
import json
from pathlib import Path
import sqlite3
import stat
import sys
import tempfile
import threading
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "pkg" / "adapter"))

from main import Extension
from peer import Error, Peer
import pending_messages


def read_pending(data):
    with closing(sqlite3.connect(Path(data) / "pending.sqlite3")) as db:
        rows = db.execute("SELECT id, at, message FROM pending ORDER BY position")
        return {mid: {"at": at, "message": json.loads(message)} for mid, at, message in rows}


class BrokenPipeWriter:
    """A stdout buffer whose write fails like a pipe whose host end is gone."""

    def __init__(self, exc=None):
        self.exc = exc or BrokenPipeError(32, "Broken pipe")

    def write(self, data):
        raise self.exc

    def flush(self):
        raise self.exc


class PendingQueue(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.data = Path(tmp.name)
        self.delivered = []

    def extension(self):
        ext = Extension()
        ext.data = self.data
        ext.peer = SimpleNamespace(
            call=lambda method, params: self.delivered.append(params["message"]),
            closed=threading.Event(),
        )
        ext.pending = ext._read_pending()
        self.addCleanup(ext.pending_db.close)
        return ext

    def test_ack_waits_for_commit_and_concurrent_inserts_survive(self):
        ext = self.extension()
        committing, release = threading.Event(), threading.Event()

        def hold_commit(sql):
            if sql == "COMMIT":
                committing.set()
                release.wait(3)

        ext.pending_db.set_trace_callback(hold_commit)
        with ThreadPoolExecutor(max_workers=2) as pool:
            first = pool.submit(ext._queue_pending, {"id": "one"})
            try:
                self.assertTrue(committing.wait(2))
                second = pool.submit(ext._queue_pending, {"id": "two"})
                self.assertFalse(first.done())
                self.assertFalse(second.done())
                self.assertEqual(read_pending(self.data), {})
            finally:
                release.set()
            self.assertTrue(first.result(timeout=3))
            self.assertTrue(second.result(timeout=3))
        self.assertEqual(list(read_pending(self.data)), ["one", "two"])

    def test_failed_prune_rolls_back_insert_and_reports_failure(self):
        ext = self.extension()
        with patch.object(pending_messages.time, "time", return_value=100):
            self.assertTrue(ext._queue_pending({"id": "old"}))
        with ext.pending_db as db:
            db.execute("""CREATE TRIGGER fail_prune BEFORE DELETE ON pending
                          BEGIN SELECT RAISE(ABORT, 'disk write failed'); END""")

        def offline(method, params):
            raise Error("hub_unavailable", "offline")

        ext.peer.call = offline
        with patch.object(pending_messages.time, "time", return_value=100 + pending_messages.PENDING_KEEP):
            self.assertFalse(ext._received({"id": "new"}))
        self.assertEqual(list(read_pending(self.data)), ["old"])
        self.assertEqual(list(ext.pending), ["old"])

    def test_flush_keeps_disk_record_when_receive_reports_closed(self):
        ext = self.extension()
        self.assertTrue(ext._queue_pending({"id": "queued", "text": "keep me"}))

        def host_gone(method, params):
            raise Error("closed", "the host went away")

        ext.peer.call = host_gone
        with self.assertLogs("larkx", level="WARNING") as logs:
            self.assertFalse(ext._flush_pending())
        self.assertTrue(any("retrying message queued" in line for line in logs.output), logs.output)
        self.assertEqual(read_pending(self.data)["queued"]["message"]["text"], "keep me")
        self.assertIn("queued", ext.pending)
        self.assertEqual(self.delivered, [])

    def test_received_persists_new_message_when_receive_reports_closed(self):
        # New pushes arriving while the host pipe is gone must be queued to
        # disk instead of being handed over-and-dropped.
        ext = self.extension()

        def host_gone(method, params):
            raise Error("closed", "the host went away")

        ext.peer.call = host_gone
        with self.assertLogs("larkx", level="WARNING") as logs:
            self.assertTrue(ext._received({"id": "fresh", "text": "new push"}))
        self.assertTrue(any("queued for retry" in line for line in logs.output), logs.output)
        self.assertEqual(read_pending(self.data)["fresh"]["message"]["text"], "new push")
        self.assertIn("fresh", ext.pending)

    def test_broken_pipe_write_during_received_is_persisted(self):
        # Raw BrokenPipeError from the stdout write must be mapped to
        # Error("closed") by Peer.call and then persisted by _received.
        ext = self.extension()
        ext.peer = Peer(handle=lambda method, params: {}, wr=BrokenPipeWriter())
        self.addCleanup(ext.peer._pool.shutdown, False)
        with self.assertLogs("larkx", level="WARNING"):
            self.assertTrue(ext._received({"id": "pipe-new", "text": "via broken pipe"}))
        self.assertEqual(read_pending(self.data)["pipe-new"]["message"]["text"], "via broken pipe")
        self.assertIn("pipe-new", ext.pending)

    def test_broken_pipe_write_during_flush_keeps_persisted_record(self):
        # The same raw OSError on the flush path must stop the flush without
        # deleting the already-durable row.
        ext = self.extension()
        self.assertTrue(ext._queue_pending({"id": "pipe-queued", "text": "durable"}))
        ext.peer = Peer(handle=lambda method, params: {}, wr=BrokenPipeWriter())
        self.addCleanup(ext.peer._pool.shutdown, False)
        with self.assertLogs("larkx", level="WARNING"):
            self.assertFalse(ext._flush_pending())
        self.assertEqual(read_pending(self.data)["pipe-queued"]["message"]["text"], "durable")
        self.assertIn("pipe-queued", ext.pending)

    def test_legacy_migration_is_durable_and_not_replayed_after_cleanup_failure(self):
        now = 100 + pending_messages.PENDING_KEEP
        legacy = self.data / "pending.json"
        legacy.write_text(json.dumps({
            "expired": {"at": 100, "message": {"id": "expired"}},
            "malformed": {"at": "bad", "message": {"id": "malformed"}},
            "one": {"at": now - 1, "message": {"id": "one", "text": "旧消息"}},
            "two": {"at": now, "message": {"id": "two"}},
        }, ensure_ascii=False), encoding="utf-8")
        with patch.object(pending_messages.time, "time", return_value=now):
            with patch.object(Path, "unlink", side_effect=PermissionError("unlink denied")):
                ext = self.extension()
            self.assertTrue(legacy.exists())
            self.assertEqual(list(read_pending(self.data)), ["one", "two"])
            self.assertEqual(stat.S_IMODE((self.data / "pending.sqlite3").stat().st_mode), 0o600)
            self.assertTrue(ext._flush_pending())
            self.assertEqual([m["id"] for m in self.delivered], ["one", "two"])
            self.assertEqual(self.delivered[0]["text"], "旧消息")

            recovered = self.extension()
            self.assertEqual(recovered.pending, {})
            self.assertFalse(legacy.exists())

    def test_expiry_and_capacity_use_queue_order_then_flush(self):
        now = 100 + pending_messages.PENDING_KEEP
        ext = self.extension()
        with patch.object(pending_messages, "PENDING_MOST", 2):
            with patch.object(pending_messages.time, "time", return_value=now - 1):
                self.assertTrue(ext._queue_pending({"id": "one"}))
                self.assertTrue(ext._queue_pending({"id": "two"}))
                self.assertTrue(ext._queue_pending({"id": "one", "updated": True}))
            with patch.object(pending_messages.time, "time", return_value=now):
                self.assertTrue(ext._queue_pending({"id": "three"}))
                self.assertEqual(list(read_pending(self.data)), ["two", "three"])
            with patch.object(pending_messages.time, "time", return_value=now + pending_messages.PENDING_KEEP - 1):
                self.assertTrue(ext._flush_pending())
        self.assertEqual([m["id"] for m in self.delivered], ["three"])
        self.assertEqual(read_pending(self.data), {})

    def test_each_enqueue_serializes_one_message(self):
        ext = self.extension()
        with patch.object(pending_messages.json, "dumps", wraps=json.dumps) as encode:
            for mid in range(pending_messages.PENDING_MOST):
                self.assertTrue(ext._queue_pending({"id": str(mid)}))
        self.assertEqual(len(read_pending(self.data)), pending_messages.PENDING_MOST)
        self.assertEqual([call.args[0] for call in encode.call_args_list],
                         [{"id": str(mid)} for mid in range(pending_messages.PENDING_MOST)])

    def test_flush_does_not_delete_replacement(self):
        ext = self.extension()
        self.assertTrue(ext._queue_pending({"id": "one", "text": "first"}))
        deliver = ext.peer.call

        def replace(method, params):
            deliver(method, params)
            self.assertTrue(ext._queue_pending({"id": "one", "text": "edited"}))

        ext.peer.call = replace
        self.assertTrue(ext._flush_pending())
        self.assertEqual(read_pending(self.data)["one"]["message"]["text"], "edited")
        ext.peer.call = deliver
        self.assertTrue(ext._flush_pending())
        self.assertEqual([m["text"] for m in self.delivered], ["first", "edited"])
        self.assertEqual(read_pending(self.data), {})

    def test_logout_clears_queue_and_fences_stopped_listener(self):
        ext = self.extension()
        entered, finish = threading.Event(), threading.Event()

        def offline_received(method, params):
            if method == "channel.receive":
                entered.set()
                finish.wait(3)
                raise Error("hub_unavailable", "offline")

        ext.peer.call = offline_received
        ext.peer.notify = lambda *args: None
        with ThreadPoolExecutor(max_workers=1) as pool:
            in_flight = pool.submit(ext._received, {"id": "in-flight"}, ext.stop)
            try:
                self.assertTrue(entered.wait(2))
                self.assertTrue(ext._queue_pending({"id": "before-logout"}, ext.stop))
                ext.logout()
            finally:
                finish.set()
            self.assertFalse(in_flight.result(timeout=3))
        self.assertEqual(read_pending(self.data), {})

    def test_logout_deletes_credentials_when_pending_db_is_read_only(self):
        ext = self.extension()
        self.assertTrue(ext._queue_pending({"id": "queued"}))
        ext.pending_db.execute("PRAGMA query_only = ON")
        ext.account, ext.link, ext.expired = "account", "up", "expired"
        ext.starting = ext.restoring = True
        ext.backend, ext.documents = Mock(), Mock()
        ext.peer.call, ext.peer.notify = Mock(), Mock()

        with self.assertLogs("larkx", level="ERROR"):
            self.assertEqual(ext.logout(), {})

        self.assertTrue(ext.stop.is_set())
        self.assertEqual(ext.pending, {})
        self.assertEqual((ext.account, ext.link, ext.expired), ("", "", ""))
        self.assertFalse(ext.starting or ext.restoring)
        ext.backend.logout.assert_called_once_with()
        ext.documents.clear_web_session.assert_called_once_with()
        ext.peer.call.assert_called_once_with("connector.secrets.delete", {"contribution": ext.contribution})
