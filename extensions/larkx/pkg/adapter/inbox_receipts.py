"""Read outgoing receipts for the pages opened in a human direct chat."""
import collections
import logging
import threading

from lark_inbox import raw_id, require_client

log = logging.getLogger("larkx")
READ_REQUEST = "messages.PullMessageReadStateRequest"
READ_PUSH = "messages.PushMessageReadCountNotice"
READ_PUSH_CMD = 41
WATCH_CHATS = 16
WATCH_MESSAGES = 48


def peer_state(state, other):
    last = state.get("lastUserReadInfo") or {}
    read = (other in (state.get("readUserIds") or [])
            or last.get("userId") == other and int(last.get("readTime") or 0) > 0)
    unread = other in (state.get("unreadUserIds") or [])
    return read if read != unread else None


class Receipts:
    def __init__(self, adapter):
        self.adapter = adapter
        self.lock = threading.Lock()
        self.watched = collections.OrderedDict()

    def fetch(self, chat, info, window, older):
        adapter = self.adapter
        if info.get("type") != adapter.U.L.entities.Chat.P2P or not adapter.me or chat == adapter.self_chat:
            return {}
        ids = [row["id"] for _, row in window if row["owner"] and raw_id(row["id"])
               and (row.get("view") or {}).get("kind") != "recalled"]
        with self.lock:
            watched = self.watched.get(chat, ())
        if not (ids or watched) or (older and not ids):
            return {}
        people = adapter.chatters(chat)
        others = [uid for uid, (_, _, bot) in people.items() if uid != adapter.me and bot is False]
        if len(people) != 2 or adapter.me not in people or len(others) != 1:
            return {}
        other = others[0]
        with self.lock:
            existing = self.watched.get(chat, ())
            # Pages are fetched backwards. Appending their IDs keeps the live
            # window subscribed when browsing beyond the watch limit.
            priority = [*existing, *reversed(ids)] if older else [*reversed(ids), *existing]
            watched = list(dict.fromkeys(priority))[:WATCH_MESSAGES]
            self.watched[chat] = watched
            self.watched.move_to_end(chat)
            if len(self.watched) > WATCH_CHATS:
                self.watched.popitem(last=False)
        batch = ids if older else watched
        try:
            reply = require_client(adapter).api(READ_REQUEST, {
                "pairs": [{"chatId": chat, "messageId": mid} for mid in batch],
                "needUsers": True,
            }) or {}
            if reply.get("status"):
                raise ValueError("gateway status %s" % reply["status"])
            states = reply.get("readStates") or {}
            return {mid: peer_state(states.get(mid) or {}, other) for mid in batch}
        except Exception as exc:
            log.warning("outgoing read receipts: %s", exc)
            return dict.fromkeys(batch)

    def affected(self, pairs):
        with self.lock:
            return {chat for pair in pairs if (chat := raw_id(pair.get("chatId")))
                    and raw_id(pair.get("messageId")) in self.watched.get(chat, ())}
