"""Legacy Feishu document notifications, independent of the IM badge stream."""
import hashlib
import logging
import threading
from datetime import datetime, timezone

import peer
import richtext

log = logging.getLogger("larkx")
DOCX = 8
KINDS = {1: "mention", 2: "comment", 3: "reply"}
PUSH_CONTENT = (1, 2, 4, 5)
PAGE_SIZE = 20
FIRST_PAGES = 6
RECONNECT_PAGES = 2
FEED_TYPES = {"inbox": 1, "done": 2}


def document_chat(source):
    key = "\0".join((source["account"], str(source["type"]), source["token"]))
    return "doc:v1:" + hashlib.sha256(key.encode()).hexdigest()


def _timestamp(value):
    value = int(value)
    if value > 10 ** 12:
        value /= 1000
    return datetime.fromtimestamp(value, timezone.utc).isoformat().replace("+00:00", "Z")


def _chunks(values, size):
    for offset in range(0, len(values), size):
        yield values[offset:offset + size]


def _unread(feed):
    return {str(mid) for mid in (feed.get("unreadMessageIds") or [])}


class DocFeed:
    def __init__(self, backend):
        self.backend = backend
        self.scan_lock = threading.Lock()
        self.push_lock = threading.Lock()
        self.pending = set()

    def push(self, payload, receive):
        backend = self.backend
        client = backend.client
        account = backend._personal_account(client)
        if not account:
            return
        request = backend.U.L.docs.PushDocFeedRequest.FromString(payload)
        if request.status not in PUSH_CONTENT or not request.HasField("docFeed"):
            return
        decode = backend.U.decoders.protobuf_to_dict
        feed = decode(request.docFeed)
        messages = {mid: decode(msg) for mid, msg in request.docMessages.items()}
        # A read or metadata-only push may omit its entities.
        if request.status == 4 or not messages or not _unread(feed) and feed.get("newMessageCount") != 0:
            known = {*messages, *(feed.get("docMessageIds") or [])}
            feed, refreshed = self.refresh(client, feed.get("id"), known)
            messages.update(refreshed)
        def forward(event):
            key = (account, event["id"], event["doc"]["notice"]["unread"])
            with self.push_lock:
                if key in self.pending:
                    return True
                self.pending.add(key)
            try:
                return receive(event)
            finally:
                with self.push_lock:
                    self.pending.remove(key)

        self.deliver(client, account, {str(feed.get("id") or ""): feed}, messages, forward)

    def refresh(self, client, feed_id, known=()):
        if not feed_id:
            raise peer.Error("missing", "飞书文档通知已不可用")
        params = {"docFeedIds": [str(feed_id)]}
        if known:
            params["missedMessageIds"] = {str(feed_id): {"messageIds": list(map(str, known))}}
        response = client.api("docs.PullDocFeedsByIdsRequest", params) or {}
        feed = (response.get("docFeeds") or {}).get(str(feed_id))
        if not feed:
            raise peer.Error("missing", "飞书文档通知已不可用")
        return feed, {**(response.get("docMessages") or {}), **(response.get("missedDocMessages") or {})}

    def deliver(self, client, account, feeds, messages, receive):
        backend = self.backend
        count = 0
        author_names = {}
        try:
            authors = list(dict.fromkeys(str(m.get("fromId")) for m in messages.values()
                                         if m.get("fromId") and int(m.get("type") or 0) in KINDS))
            if authors:
                author_names = {uid: backend.user_name(uid, "") for uid in authors}
        except Exception as exc:
            log.info("document notice author lookup: %s", type(exc).__name__)
        for key, message in sorted(messages.items(), key=lambda row: int(row[1].get("createTime") or 0)):
            if backend.client is not client:
                return False
            mid, feed_id = str(message.get("id") or key), str(message.get("docFeedId") or "")
            feed = feeds.get(feed_id)
            if not feed and not feed_id and len(feeds) == 1:
                feed_id, feed = next(iter(feeds.items()))
            kind = KINDS.get(int(message.get("type") or 0))
            if not kind or not feed or not mid.isdecimal() or not feed_id.isdecimal():
                continue
            source = {"account": account, "feed_id": feed_id, "token": feed.get("token") or "",
                      "type": int(feed.get("type") or 0), "url": feed.get("url") or ""}
            if not source["token"] or not source["type"]:
                continue
            sender = str(message.get("fromId") or "")
            rich = message.get("richText")
            body = (richtext.to_text(backend.U.L, rich).strip() if rich else "") or message.get("content") or ""
            notice = {"id": mid, "feed_id": feed_id, "kind": kind, "unread": mid in _unread(feed)}
            # DocMessage IDs are notification IDs. Use only explicitly typed IDs from the source.
            for field in ("commentId", "replyId"):
                value = message.get(field)
                if value:
                    notice["comment_id" if field == "commentId" else "reply_id"] = str(value)
            event = {"id": "doc:" + mid, "chat_id": document_chat(source), "chat_kind": "doc",
                     "chat": feed.get("title") or "云文档", "text": body.strip(), "at_me": bool(message.get("isAtMe")),
                     "sender": sender, "sender_name": author_names.get(sender) or "",
                     "owner": sender == account.partition(":")[2],
                     "doc": {"source": source, "notice": notice}}
            at = message.get("createTime") or feed.get("updateTime")
            if at:
                event["at"] = _timestamp(at)
            if receive(event) is False:
                return False
            count += 1
        return count

    def _page(self, client, feed_type, cursor):
        params = {"type": feed_type, "pullFeedType": feed_type + 1, "businessType": 2,
                  "withMessageEntity": True, "count": PAGE_SIZE, "pullType": 2 if cursor else 1}
        if cursor:
            params["cursor"] = str(cursor)
        result = client.api("feed.PullFeedCardsRequest", params) or {}
        if not set(result).intersection(("cards", "docFeeds", "docMessages", "userId", "nextCursor")):
            raise peer.Error("unavailable", "暂时无法拉取飞书文档通知")
        feeds = dict(result.get("docFeeds") or {})
        messages = dict(result.get("docMessages") or {})
        for feed_id, feed in feeds.items():
            known = set(feed.get("docMessageIds") or [])
            if feed.get("lastMessageId"):
                known.add(feed["lastMessageId"])
            missing = sorted((_unread(feed) | {str(mid) for mid in known}) - messages.keys())
            for part in _chunks(missing, PAGE_SIZE):
                try:
                    _, found = self.refresh(client, feed_id, part)
                except peer.Error as exc:
                    if exc.code != "missing":
                        raise
                    log.info("document feed disappeared during scan")
                    break
                messages.update(found)
        return feeds, messages, str(result.get("nextCursor") or "")

    def scan(self, receive, state, save, stop):
        if not self.scan_lock.acquire(blocking=False):
            return
        try:
            client = self.backend.client
            account = self.backend._personal_account(client)
            if not account:
                return
            for name, feed_type in FEED_TYPES.items():
                checkpoint = state.get(account + ":" + name, {})
                cursor = checkpoint.get("cursor") or ""
                fallback = False
                limit = checkpoint.get("remaining") or (RECONNECT_PAGES if checkpoint.get("complete") else FIRST_PAGES)
                for index in range(limit):
                    if stop.is_set() or client is not self.backend.client:
                        return
                    try:
                        feeds, messages, next_cursor = self._page(client, feed_type, cursor)
                    except (OSError, peer.Error):
                        if not cursor or fallback:
                            raise
                        cursor, fallback = "", True
                        feeds, messages, next_cursor = self._page(client, feed_type, cursor)
                    count = self.deliver(client, account, feeds, messages, receive)
                    if count is False:
                        return
                    checkpoint = {"cursor": next_cursor if next_cursor != cursor else "",
                                  "remaining": limit - index - 1, "complete": bool(checkpoint.get("complete")),
                                  "last_success": datetime.now(timezone.utc).isoformat(),
                                  "last_id": max(messages, key=lambda mid: int(mid) if str(mid).isdigit() else 0, default="")}
                    state[account + ":" + name] = checkpoint
                    save(state)
                    if not next_cursor or next_cursor == cursor:
                        break
                    cursor = next_cursor
                state[account + ":" + name] = {**checkpoint, "cursor": "", "remaining": 0, "complete": True}
                save(state)
        except Exception as exc:
            log.warning("document notification scan interrupted: %s", type(exc).__name__)
        finally:
            self.scan_lock.release()

    def mark_read(self, request, client, claim):
        source, mid = request["source"], request["notice"]
        try:
            feed, _ = self.refresh(client, source["feed_id"])
        except OSError as exc:
            raise peer.Error("unavailable", "未能取得飞书通知的最新状态") from exc
        if str(feed.get("token")) != source["token"] or int(feed.get("type") or 0) != source["type"]:
            raise peer.Error("missing", "飞书通知已变更")
        if mid not in _unread(feed):
            return {"status": "read"}
        key = "read:" + source["account"] + ":" + mid
        if self.backend.client is not client or self.backend.personal_account() != source["account"]:
            raise peer.Error("account_mismatch", "飞书扫码账号已变更")
        if claim(key):
            try:
                client.api("docs.PutReadDocMessagesRequest", {"messageIds": [mid], "token": source["token"],
                                                               "type": source["type"]})
            except Exception as exc:
                log.info("document read request had no usable receipt: %s", type(exc).__name__)
        for attempt in range(2):
            if attempt:
                threading.Event().wait(0.6)
            try:
                latest, _ = self.refresh(client, source["feed_id"])
            except (OSError, peer.Error):
                continue
            if str(latest.get("token")) == source["token"] and int(latest.get("type") or 0) == source["type"] and mid not in _unread(latest):
                return {"status": "read"}
        raise peer.Error("uncertain", "暂未确认飞书已读，请到飞书查看")
