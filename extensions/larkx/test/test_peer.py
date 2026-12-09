"""Peer.call error mapping at the host pipe boundary."""
import io
from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "pkg" / "adapter"))

from peer import Error, Peer


class BrokenWriter:
    """A stdout buffer whose write fails like a pipe whose host end is gone."""

    def __init__(self, exc):
        self.exc = exc

    def write(self, data):
        raise self.exc

    def flush(self):
        raise self.exc


class PeerCallErrorMapping(unittest.TestCase):
    def make_peer(self, wr):
        peer = Peer(handle=lambda method, params: {}, wr=wr)
        self.addCleanup(peer._pool.shutdown, False)
        return peer

    def test_broken_pipe_write_becomes_closed_error(self):
        peer = self.make_peer(BrokenWriter(BrokenPipeError(32, "Broken pipe")))
        with self.assertRaises(Error) as caught:
            peer.call("channel.receive", {"message": {"id": "m1"}})
        self.assertEqual(caught.exception.code, "closed")
        self.assertEqual(caught.exception.message, "the host went away")
        self.assertIsInstance(caught.exception.__cause__, BrokenPipeError)

    def test_other_oserror_write_becomes_closed_error(self):
        peer = self.make_peer(BrokenWriter(OSError("write failed")))
        with self.assertRaises(Error) as caught:
            peer.call("channel.receive", {"message": {"id": "m2"}})
        self.assertEqual(caught.exception.code, "closed")
        self.assertEqual(caught.exception.message, "the host went away")
        self.assertIsInstance(caught.exception.__cause__, OSError)

    def test_unanswered_call_still_times_out_as_timeout(self):
        # concurrent.futures.TimeoutError is an OSError subclass on Python 3.11+,
        # so the FutureTimeout handler must stay ahead of the OSError mapping.
        peer = self.make_peer(io.BytesIO())
        with self.assertRaises(Error) as caught:
            peer.call("ping", {}, wait=0.05)
        self.assertEqual(caught.exception.code, "timeout")
        self.assertIn("ping", caught.exception.message)


if __name__ == "__main__":
    unittest.main()
