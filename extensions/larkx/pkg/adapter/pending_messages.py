"""Persist and retry incoming messages while the hub is away."""
import json
import logging
import os
import time

import peer

log = logging.getLogger("larkx")
PENDING_KEEP = 86400
PENDING_MOST = 500
PENDING_WAITS = (2, 5, 10, 30)  # seconds between flush retries while the hub is away
RETRYABLE_RECEIVE = ("hub_unavailable", "timeout")


class PendingMessages:
    # Undelivered incoming messages, by id: kept on disk while the hub is away.

    def _pending_file(self):
        return os.path.join(self.data, "pending.json")

    def _read_pending(self):
        try:
            with open(self._pending_file()) as f:
                raw = json.load(f)
        except FileNotFoundError:
            return {}
        except ValueError:
            log.warning("pending.json is damaged; starting it over")
            return {}
        if not isinstance(raw, dict):
            return {}
        old = time.time() - PENDING_KEEP
        return {k: v for k, v in raw.items()
                if isinstance(v, dict) and isinstance(v.get("message"), dict) and v.get("at", 0) > old}

    def _prune_pending_locked(self):
        old = time.time() - PENDING_KEEP
        self.pending = {k: v for k, v in self.pending.items() if v.get("at", 0) > old}
        while len(self.pending) > PENDING_MOST:
            self.pending.pop(next(iter(self.pending)))

    def _save_pending(self):
        if not self.data:
            return True
        try:
            with self.write_mu:
                with self.mu:
                    self._prune_pending_locked()
                    snapshot = dict(self.pending)
                self._write_json_locked(self._pending_file(), snapshot)
            return True
        except OSError as e:
            log.error("saving pending messages: %s", e)
            return False

    def _queue_pending(self, m):
        mid = m.get("id") or ""
        if not mid:
            return False
        source = (m.get("doc") or {}).get("source") or {}
        if source.get("account"):
            mid = source["account"] + ":" + mid
        with self.mu:
            was_empty = not self.pending
            prev = self.pending.get(mid)
            if prev and not prev["message"].get("updated") and m.get("updated"):
                m = dict(m)
                m.pop("updated", None)
            self.pending[mid] = {"at": time.time(), "message": m}
            self._prune_pending_locked()
        saved = self._save_pending()
        if was_empty:
            self.pending_wake.set()
        return saved

    def _wake_pending(self):
        with self.mu:
            has = bool(self.pending)
        if has:
            self.pending_wake.set()

    def _flush_pending(self):
        with self.mu:
            items = list(self.pending.items())
        if not items:
            return True
        changed = False
        ok = True
        for mid, rec in items:
            if self.peer.closed.is_set():
                ok = False
                break
            try:
                self.peer.call("channel.receive", {"contribution": self.contribution, "message": rec["message"]})
            except peer.Error as e:
                if e.code in RETRYABLE_RECEIVE:
                    log.warning("retrying message %s: %s", mid, e.message)
                    ok = False
                    break
                log.warning("dropping message %s: %s", mid, e.message)
            with self.mu:
                if self.pending.get(mid) is rec:
                    self.pending.pop(mid, None)
                    changed = True
        if changed:
            self._save_pending()
        return ok

    def _flush_loop(self):
        tries = 0
        while not self.peer.closed.is_set():
            with self.mu:
                has = bool(self.pending)
            if not has:
                tries = 0
                self.pending_wake.wait()
                self.pending_wake.clear()
                continue
            self.pending_wake.clear()
            if self._flush_pending():
                tries = 0
                continue
            wait = PENDING_WAITS[tries] if tries < len(PENDING_WAITS) else PENDING_WAITS[-1]
            tries += 1
            if self.pending_wake.wait(wait):
                tries = 0
