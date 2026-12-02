"""Feishu sign-in, message normalization and sending through LarkAgentX."""
import base64
import collections
import importlib
import json
import logging
import os
import re
import sys
import threading
import time
import types
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import actions
import forward_view
import history
import lark_inbox
import message_view
import richtext
from lark_ws import PushStream
from link_preview_fetch import LinkPreviews

log = logging.getLogger("larkx")

QR_WAITING, QR_SCANNED, QR_DONE, QR_EXPIRED, QR_FAILED = "waiting", "scanned", "done", "expired", "failed"
QR_STATUS = {1: QR_WAITING, 2: QR_SCANNED, 3: QR_FAILED, 4: QR_FAILED, 5: QR_EXPIRED}

MSG_FILE, MSG_TEXT, MSG_IMAGE, MSG_SYSTEM = 3, 4, 5, 6
CHAT_P2P = 1
CHATTER_USER = 1
CHATTER_BOT = 2  # Chatter.type: a bot or app, not a person
TAG_BOT = "bot"  # chat_tags of a direct chat with a bot
CMD_PUT_MESSAGE = 5
CARD_HISTORY_COMMANDS = {"8", "43", "8108", "8109", "8111"}  # Message and thread history reads.
CARD_HISTORY_VERSION = "7.20.0"
SIGNED_OUT_RECHECK = 2  # seconds before asking Feishu again whether a session is really gone
REQUEST_FRESH = 600  # seconds: an older message is history to Collie, never a request
WORKING_REACTION = "OnIt"  # the reaction a request gets when Collie takes it: 「在做了」
DOC_FEED_NEWS = (1, 2, 5)  # PushDocFeedRequest.Status NEW, UPDATE, CREATE
DOC_KINDS = {1: "在文档里@了你", 2: "评论了文档", 3: "回复了评论"}  # DocMessage.Type MENTION, COMMENT, REPLY
DOC_CHAT = "doc:"  # a document's comments are a chat of their own
MEDIA_MOST = 20 << 20
CHAT_TOPICS = 3  # Chat.ChatMode THREAD_V2: a topic group, whose unread count is new topics
READ_BATCH = 100
CHATTER_BATCH = 50
HISTORY_FIELDS = ("id", "chat_id", "sender", "text", "preview", "sender_name", "owner", "at", "view",
                  "thread_id", "root_id")  # a history.recent entry
AT_ALL = "all"  # the user id of an @所有人
# A picture by its key on Feishu's CDN, 180 px: groups give only a key (and a plain-http origin).
FEISHU_PICTURE = "https://s1-imfile.feishucdn.com/static-resource/v1/%s~?image_size=180x180&cut_type=&quality=&format=image&sticker_format=.webp"
FEISHU_EMOJI = "https://sf3-cn.feishucdn.com/obj/lark-reaction-cn/%s"
FEISHU_CUSTOM_EMOJI = "https://s1-imfile.feishucdn.com/static-resource/v1/%s"
EMOJI_TTL = 24 * 3600
DM_LOOKUPS_A_SYNC = 10  # direct chats whose people one read-state answer may look up
NAME_TTL = 3600
RECENT_MOST = 2000
# A group Meego (飞书项目) opened for one story or issue: its description is the
# item's link, and its name ends in a tag Feishu cuts off when the name is long.
MEEGO_LINK = re.compile(r"https?://(?:meego|project)\.[\w.-]+/[\w.-]+/(story|issue)/detail/\d+\S*")
MEEGO_NAME = {"story": "[需求同步群]", "issue": "[缺陷同步群]"}
CREDENTIAL_FIELDS = ("cookies", "saved_at", "device_id", "app_key", "user_id", "csrf_token", "web_app_id")


def is_request(text, word):
    """text starts with the trigger word, as Collie reads it: then a space, a colon or nothing."""
    s = (text or "").lstrip()
    if not word or s[:len(word)].lower() != word.lower():
        return False
    rest = s[len(word):]
    return rest == "" or rest[0].isspace() or rest[0] in ":："


class Expired(Exception):
    """Feishu signed this session out: scan again."""


class Unreachable(OSError):
    """Feishu could not be reached (a timeout, no connection, a server error): try again, the sign-in stands."""


def network_failure(msg):
    """Upstream tells a network failure from a signed-out session only in its message."""
    return "网络" in msg


def short_reason(msg):
    """Upstream's message without its advice to import cookies again, which a network failure doesn't need."""
    first = (msg or "").strip().splitlines()[0] if (msg or "").strip() else ""
    return first.replace("凭证已过期或无效: ", "").replace("(先检查网络,不一定是凭证问题)", "")


class NotSent(Exception):
    """The send surely did not go out."""


class Unsure(Exception):
    """The send may have gone out: never sent again."""


def gateway_post(url, *, headers, **kwargs):
    import requests

    # Older command versions receive the upgrade placeholder instead of Card JSON 2.0.
    if headers["x-command"] in CARD_HISTORY_COMMANDS:
        headers = {**headers, "x-command-version": CARD_HISTORY_VERSION}
    return requests.post(url, headers=headers, **kwargs)


def load_upstream(root, data_dir, region):
    """LarkAgentX's modules, without its package __init__ (which pulls in its agent and database)."""
    os.environ["LARKX_HOME"] = data_dir
    os.environ["LARKX_REGION"] = region
    pkg = types.ModuleType("larkx")
    pkg.__path__ = [os.path.join(root, "larkx")]
    sys.modules["larkx"] = pkg
    mod = importlib.import_module
    client = mod("larkx.client")
    # Replace only the pinned client's HTTP transport, keeping its request and protobuf handling.
    client.requests = types.SimpleNamespace(post=gateway_post)
    return types.SimpleNamespace(
        auth=mod("larkx.auth"), client=client, region=mod("larkx.region"), media=mod("larkx.media"),
        builders=mod("larkx.proto.builders"), decoders=mod("larkx.proto.decoders"), ids=mod("larkx.proto.ids"),
        P=mod("larkx.proto.proto_pb2"), L=mod("larkx.proto.lark_all_pb2"), gateway=mod("larkx.proto.gateway"))


def chat_tags(info):
    """What a group is besides a group, for Collie's 收件箱 rules: meego-story, meego-issue."""
    link = MEEGO_LINK.fullmatch((info.get("description") or "").strip())
    name = info.get("name") or ""
    return ["meego-" + kind for kind, tag in MEEGO_NAME.items() if link and link.group(1) == kind or tag in name]


def picture_url(image):
    """An https address of an image entity (a person's avatar): the thumbnail, else the original."""
    for part in ("thumbnail", "origin"):
        for u in (image.get(part) or {}).get("urls") or []:
            if str(u).startswith("https://"):
                return u
    return ""


def unread_of(info):
    """A chat's unread count as Feishu's own list shows it: messages, or new topics in a topic group."""
    if info.get("chatMode") == CHAT_TOPICS:
        last, read = info.get("lastThreadPositionBadgeCount"), info.get("readThreadPositionBadgeCount")
        tail, position = info.get("lastThreadPosition"), info.get("readThreadPosition")
    else:
        last, read = info.get("lastMessagePositionBadgeCount"), info.get("readPositionBadgeCount")
        tail, position = info.get("lastMessagePosition"), info.get("readPosition")
    unread = max(0, int(last or 0) - int(read or 0))
    if tail is not None and position is not None:
        unread = min(unread, max(0, int(tail) - int(position)))
    return unread


def make_auth(U, region, saved, on_save):
    """A LarkAuth whose credentials come from and go to the host."""

    class Auth(U.auth.LarkAuth):
        def load(self):
            d = saved or {}
            if not d.get("cookies"):
                return False
            self.region = U.region.get_region(d.get("region") or region)
            for k in CREDENTIAL_FIELDS:
                setattr(self, k, d.get(k, {} if k == "cookies" else 0 if k == "saved_at" else ""))
            return True

        def save(self):
            on_save(dump(self))

    return Auth(path=Path(os.devnull))


def dump(auth):
    """What is kept of a sign-in."""
    d = {k: getattr(auth, k) for k in CREDENTIAL_FIELDS}
    d["region"] = auth.region.name
    return d


class _Names:
    """Looked-up names, kept an hour."""

    def __init__(self):
        self._m = {}
        self._mu = threading.Lock()

    def get(self, key, look):
        with self._mu:
            hit = self._m.get(key)
        if hit and time.time() - hit[1] < NAME_TTL:
            return hit[0]
        try:
            name = look() or ""
        except Exception as e:
            log.warning("name of %s: %s", key, e)
            name = ""
        self.put(key, name)
        return name

    def put(self, key, value):
        with self._mu:
            self._m[key] = (value, time.time())
            if len(self._m) > RECENT_MOST:
                old = time.time() - NAME_TTL
                self._m = {k: v for k, v in self._m.items() if v[1] > old}

    def peek(self, key):
        """What is kept for key, still fresh; None when nothing is."""
        with self._mu:
            hit = self._m.get(key)
        return hit[0] if hit and time.time() - hit[1] < NAME_TTL else None


class Feishu:
    def __init__(self, U, region, on_save):
        self.U = U
        self.region = region
        self.on_save = on_save
        self._link_previews = None
        self.self_chat = ""
        self.qr = None
        self.qr_status = QR_WAITING
        self.recent = collections.OrderedDict()  # message id -> (topic root id, text)
        self.pending_docs = set()  # comments being handed to the hub
        self.own_cids = collections.OrderedDict()  # what this adapter sent: its echo is not news
        self._mu = threading.Lock()
        self._emoji_lock = threading.Lock()
        self._set_client(None)
        self._pushes = PushStream(U, self._mu, lambda: self.client, self._deliver, self._deliver_doc_comments,
                                  self.signed_out, on_calendar_change=lambda: self.history.invalidate_calendars(),
                                  on_read_change=lambda pairs: self.history.changed_receipts(pairs))
        self._react_pool = ThreadPoolExecutor(max_workers=2)  # reactions never wait behind a push
        self.trigger = ""  # Collie's trigger word (channel.settings): your own request is marked at once
        self.defer_group = False
        self.self_mention = True  # @自己唤起: @-mentioning yourself is a request
        self.ignored = False  # 来源策略 ignores this extension: nothing gets marked
        self.group_topics = True  # 群话题各开对话: each group topic is a conversation of its own
        self.marked = collections.OrderedDict()  # message ids already marked as being worked on
        self.msg_chat = collections.OrderedDict()  # message id -> its chat, for the unread @ list
        self._primary_cal = None  # cached primary calendar id

    # Signing in.

    def _set_client(self, client, account=""):
        with self._mu:
            if self._link_previews is not None:
                self._link_previews.close()
            self.client = client
            self.me = account
            self.names = _Names()
            self._emojis = None  # (expires, {emoji_key: (label, url)})
            self._link_previews = LinkPreviews(self, client)
            self.history = history.History(self, self._link_previews)
            self.native_inbox = lark_inbox.Inbox(self)

    def restore(self, saved):
        """Signs in with kept credentials; the account's name. Raises Expired, or OSError for the network."""
        auth = make_auth(self.U, self.region, saved, self.on_save)
        try:
            client = self.U.client.LarkClient(auth)  # checks the session first
        except self.U.auth.AuthExpired as e:
            if not network_failure(str(e)) and self.signed_out(auth):
                raise Expired(str(e))
            raise Unreachable(short_reason(str(e)))
        self._set_client(client, str(auth.user_id))
        try:
            self.self_chat = str(self.client.create_chat(self.me) or "")
        except Exception as e:
            log.warning("own chat: %s", e)
        return self.user_name(self.me, self.self_chat) or self.me

    def signed_out(self, auth=None):
        """Feishu says, asked a second time a moment later, that the session is gone. A failure to reach it is no."""
        auth = auth or (self.client.auth if self.client else None)
        if auth is None:
            return False
        time.sleep(SIGNED_OUT_RECHECK)
        ok, msg = auth.validate()
        return not ok and not network_failure(msg)

    def login_begin(self):
        self.qr = self.U.auth.QrLogin(self.U.region.get_region(self.region))
        self.qr_status = QR_WAITING
        return self.qr.qr_content

    def login_poll(self):
        """One poll of the QR code: QR_WAITING, QR_SCANNED, QR_DONE, QR_EXPIRED or QR_FAILED."""
        def seen(status, step):
            self.qr_status = QR_STATUS.get(status, self.qr_status)

        ok, _ = self.qr.wait(timeout=1, interval=1, on_status=seen)
        return QR_DONE if ok else self.qr_status

    def login_finish(self):
        """The account's name; its credentials have gone to on_save."""
        auth = make_auth(self.U, self.region, None, self.on_save)
        self.qr.finish(auth)  # validates and saves
        self.qr = None
        return self.restore(dump(auth))

    def logout(self):
        self.stop()
        self._set_client(None)
        self.self_chat, self._emojis, self._primary_cal = "", None, None

    # Receiving.

    def listen(self, on_message, on_link, stop):
        self._pushes.listen(on_message, on_link, stop)

    def stop(self):
        self._pushes.stop()

    def _deliver_doc_comments(self, payload, on_message):
        """Hands new document comments, replies and mentions to the hub."""
        from protobuf_to_dict import protobuf_to_dict

        L = self.U.L
        req = L.docs.PushDocFeedRequest.FromString(payload)
        if req.status not in DOC_FEED_NEWS:
            return
        feed = req.docFeed
        for dm in sorted(req.docMessages.values(), key=lambda d: d.createTime):
            what = DOC_KINDS.get(dm.type)
            mid = DOC_CHAT + dm.id
            if not what or not dm.id:
                continue
            with self._mu:
                if mid in self.recent or mid in self.pending_docs:
                    continue
                self.pending_docs.add(mid)
            try:
                body = (richtext.to_text(L, protobuf_to_dict(dm.richText)) if dm.HasField("richText") else "") or dm.content
                sender = str(dm.fromId)
                # The text opens with who did what, so a comment never starts with the trigger word:
                # nothing here asks for an answer that could not be sent.
                m = {"id": mid, "chat_id": DOC_CHAT + (feed.id or dm.docFeedId), "chat": feed.title or "云文档",
                     "chat_kind": "doc", "sender": sender, "owner": bool(self.me) and sender == self.me,
                     "sender_name": self.user_name(sender, ""), "thread": feed.id or dm.docFeedId,
                     "text": "（%s%s）\n%s" % (what, "：" + feed.url if feed.url else "", body.strip())}
                if dm.createTime:
                    at = dm.createTime / (1000 if dm.createTime > 10 ** 12 else 1)
                    m["at"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(at))
                # Feed updates repeat earlier comments. Only remember those the hub accepted.
                if on_message(m) is not False:
                    self._remember(mid, "", "")
            finally:
                with self._mu:
                    self.pending_docs.remove(mid)

    def _deliver(self, msg, on_message, got=None):
        try:
            self._quick(msg, got)
        except Exception as e:
            log.warning("marking %s: %s", msg.get("msg_id"), e)
        try:
            m = self.normalize(msg)
        except Exception as e:
            log.warning("message %s: %s", msg.get("msg_id"), e)
            return
        if m is not None:
            on_message(m)

    def normalize(self, msg):
        """An upstream push message as the host's channel.receive message, or None."""
        mid, chat, sender = str(msg.get("msg_id") or ""), str(msg.get("chat_id") or ""), str(msg.get("from_id") or "")
        mtype = msg.get("msg_type")
        if not mid or not chat:
            return None
        with self._mu:
            inbox = self.history
        inbox.invalidate(chat)
        if mtype == MSG_SYSTEM:
            return None  # system notices appear in history without increasing the unread count
        with self._mu:
            if msg.get("cid") and msg["cid"] in self.own_cids:
                return None
            seen_before = mid in self.recent
        p2p = msg.get("chat_type") == CHAT_P2P
        info = self.chat_info(chat)
        topic_mode = not p2p and self.U.decoders.is_thread_chat(info)
        root = message_view.topic_root(self.U.L.entities.Message, mid, lark_inbox.raw_id(msg.get("root_id")),
                                       msg.get("thread_message_type"), topic_mode=topic_mode)
        out = {"id": mid, "chat_id": chat, "sender": sender, "owner": bool(self.me) and sender == self.me}
        if root:
            out["root_id"] = root
            out["thread_id"] = lark_inbox.raw_id(msg.get("thread_id")) or root
        created, updated = int(msg.get("create_time") or 0), int(msg.get("update_time") or 0)
        if seen_before or (mtype == message_view.CARD and created and updated > created):
            out["updated"] = True
        data = msg.get("content_data") or {}
        view, preview = self.describe_message(msg)
        if view:
            out["view"] = view
            if view.get("kind") == "calendar":
                actions.enrich_calendars(self, [(msg, out)])
        if preview:
            out["preview"] = preview
        if mtype in (richtext.MSG_POST, MSG_TEXT):
            text, mention = self._written(sender, data)
            if not p2p and self.me:
                users = richtext.at_users(self.U.L, data.get("richText"), complete=True)
                if users is not None:
                    out["other_mention"] = bool(users - {self.me})
                if (sender != self.me and sender and not out.get("updated")
                        and not out.get("other_mention", True) and is_request(text, self.trigger or "/ai")):
                    key = "sender_type:" + sender
                    if self.names.peek(key) is None:
                        self.cache_chat_profiles(chat, [sender])
                    if (sender_type := self.names.peek(key)) is not None:
                        out["human_sender"] = sender_type == CHATTER_USER
            if mention:
                out["mention"] = True
            elif sender != self.me and self._at_me(data):
                out["at_me"] = True
        elif mtype in (MSG_IMAGE, MSG_FILE):
            text = ""
            blob = self._download(msg)
            if blob:
                out["images" if mtype == MSG_IMAGE else "files"] = [blob]
            else:
                out["unsupported"] = ["图片（没能下载）" if mtype == MSG_IMAGE else "文件 %s（没能下载）" % data.get("name", "")]
        else:
            text = preview
        out["text"] = text
        with self._mu:
            quoted = self.recent.get(str(msg.get("parent_id") or ""))
        if quoted:
            out["quote"] = quoted[1]
        if self.group_topics and not p2p:
            # A group topic is a conversation of its own: the one it is in, or the one its answer opens under it.
            out["thread"] = root or mid
        self._remember(mid, root, text, again=True)
        out["sender_name"] = self.user_name(sender, chat)
        if p2p:
            peer = self.peer(chat, "" if out["owner"] else sender)
            out["chat_kind"] = "self" if peer is None or chat == self.self_chat else "dm"
            out["chat"] = self.dm_name(chat, peer, out["sender_name"] if not out["owner"] else "")
            tags = self.dm_tags(chat)
            if tags is not None:
                out["chat_tags"] = tags
            pic = self.dm_picture(chat)
        else:
            out["chat_kind"] = "group"
            out["chat"] = info.get("name") or ""
            tags = chat_tags(info)
            if tags:
                out["chat_tags"] = tags
            pic = self.group_picture(info)
        if pic:
            out["chat_avatar"] = pic
        if "isRemind" in info:
            out["muted"] = not info["isRemind"]  # 免打扰 is isRemind off
        folded = self.folded(chat)
        if folded is not None:
            out["folded"] = folded
        if at := history.message_at(msg):
            out["at"] = at
        link_msg = msg if mtype in (richtext.MSG_POST, MSG_TEXT) else None
        if (msg.get("position") or 0) < 0:
            entry = {k: out[k] for k in HISTORY_FIELDS if k in out}
            inbox.saw_topic_reply(chat, link_msg, entry)
        if link_msg is not None:
            if out.get("view") is not None:
                out["view"] = dict(out["view"])
            inbox.previews.enrich([(link_msg, out)])
            if inbox is not self.history:
                return None
        return out

    def _remember(self, mid, root, text, again=False):
        """Keeps a message's topic root and text; False when it was kept already (unless again)."""
        with self._mu:
            if mid in self.recent and not again:
                return False
            self.recent[mid] = (root, text)
            while len(self.recent) > RECENT_MOST:
                self.recent.popitem(last=False)
            return True

    def chats_now(self, chats):
        """Chats as Feishu has them right now (not the hour-old ones names use), by id."""
        out = {}
        ids = [c for c in chats if str(c).isdigit()]
        for i in range(0, len(ids), READ_BATCH):
            r = lark_inbox.require_client(self).api("chats.PullChatsByIdsRequest", {"chatIds": ids[i:i + READ_BATCH]}) or {}
            out.update(r.get("chats") or {})
        return out

    def unread(self, chats):
        """Each chat's unread count in Feishu, and whether an unread message there @-mentions you or
        everyone; chats it doesn't know are left out. When the @ list can't be read, at_me isn't said."""
        try:
            at = self.at_chats()
        except Exception as e:
            log.warning("unread @ messages: %s", e)
            at = None
        out, looked = {}, 0
        sample = history.read_sample()
        for k, v in self.chats_now(chats).items():
            out[k] = {"unread": unread_of(v)}
            stream = "t" if v.get("chatMode") == CHAT_TOPICS else "m"
            if boundary := history.read_boundary(v, stream, self.me):
                out[k]["boundary"] = {**boundary, **sample}
            if at is not None:
                out[k]["at_me"] = k in at
            if v.get("type") == CHAT_P2P:
                # A direct chat's name and picture are the other person's: a call each, so a few an answer.
                if k != self.self_chat and self.names.peek("chatters:" + k) is None:
                    if looked >= DM_LOOKUPS_A_SYNC:
                        continue
                    looked += 1
                peer = self.peer(k)
                if peer is None or peer[0]:
                    out[k]["name"] = self.dm_name(k, peer)
                tags = self.dm_tags(k)
                if tags is not None:
                    out[k]["tags"] = tags
                pic = self.dm_picture(k)
            else:
                if v.get("name"):
                    out[k]["name"] = v["name"]
                pic = self.group_picture(v)
            if pic:
                out[k]["avatar"] = pic
        return out

    def group_picture(self, info):
        """A group's picture on Feishu's CDN (Lark's isn't known: none)."""
        key = (info.get("avatar") or {}).get("key") or ""
        return FEISHU_PICTURE % key if key and self.region == "feishu" else ""

    def dm_picture(self, chat):
        """A direct chat's picture: the other person's avatar, yours in your chat with yourself."""
        people = self.chatters(chat)
        other = next((v for k, v in people.items() if k != self.me), None) or people.get(self.me)
        return other[1] if other else ""

    def chatters(self, chat):
        """A direct chat's people, {user id: (name, picture, bot flag or None)}, cached for an hour."""
        if self.client is None:
            return {}

        def look():
            r = self.client.api("chats.PullChatChattersRequest", {"chatId": chat, "needChatters": True, "limit": 10}) or {}
            people = {k: [v.get("localizedName") or v.get("name") or "", picture_url(v.get("avatar") or {}), v["type"] == CHATTER_BOT if v.get("type") in (CHATTER_USER, CHATTER_BOT) else None]
                      for k, v in (r.get("chatters") or {}).items()}
            return json.dumps(people, ensure_ascii=False) if people else ""

        got = self.names.get("chatters:" + chat, look)
        return {k: tuple(v) for k, v in json.loads(got).items()} if got else {}

    def at_chats(self):
        """The chats of the unread messages that @-mention you or everyone, as Feishu keeps them
        (cards too), the newest hundred: their chats looked up once a message."""
        ids = [str(i) for i in (self.client.api("messages.PullUnreadAtMessageIdsRequest", {}) or {}).get("messageIds") or []]
        unknown = [i for i in ids if i not in self.msg_chat]
        for i in range(0, len(unknown), READ_BATCH):
            got = (self.client.api("messages.PullMessagesByIdsRequest", {"messageIds": unknown[i:i + READ_BATCH]}) or {}).get("messages") or {}
            with self._mu:
                for mid, m in got.items():
                    self.msg_chat[str(mid)] = str(m.get("chatId") or "")
                while len(self.msg_chat) > RECENT_MOST:
                    self.msg_chat.popitem(last=False)
        return {self.msg_chat.get(i) for i in ids} - {"", None}

    def mark_read(self, chats, max_unread=None):
        """Marks chats read up to their last message, as opening them in Feishu does. Topic groups keep
        a read position a topic at a time, so they are left alone. Answers (marked, {chat: why not})."""
        marked, failed = [], {}
        max_unread = max_unread or {}
        infos = self.chats_now(chats)
        for chat in chats:
            info = infos.get(chat)
            if info is None:
                failed[chat] = "飞书里没有这个会话"
            elif info.get("chatMode") == CHAT_TOPICS:
                failed[chat] = "话题群不支持"
            elif chat in max_unread and unread_of(info) > max_unread[chat]:
                failed[chat] = "会话有新的未读消息"
            elif unread_of(info) == 0:
                marked.append(chat)
            else:
                try:
                    if info.get("lastMessagePosition") is None:
                        raise ValueError("飞书没有返回会话末尾位置")
                    self._write_read_position(lark_inbox.require_client(self), chat, int(info["lastMessagePosition"]))
                except Exception as e:
                    failed[chat] = str(e)[:200]
                else:
                    marked.append(chat)
        return marked, failed

    def mark_read_through(self, chat, account, position):
        with self._mu:
            client = lark_inbox.require_client(self)
            if not account or account != self.me:
                raise ValueError("飞书登录账号已变更")
        self._write_read_position(client, chat, position)

    def _write_read_position(self, client, chat, position):
        params = {"chatId": chat, "maxPosition": position}
        result = lark_inbox._request(self, "messages.PutReadMessagesRequest", params, client=client)
        confirmed = result.get("readPosition")
        if confirmed is None or int(confirmed) < position:
            result = lark_inbox._request(self, "chats.PullChatsByIdsRequest", {"chatIds": [chat]}, client=client)
            confirmed = result.get("chats", {}).get(chat, {}).get("readPosition")
        if confirmed is None or int(confirmed) < position:
            raise ValueError("飞书没有确认已读位置 %d" % position)
        self.history.invalidate(chat)
        self.native_inbox.invalidate(chat)

    def chat_info(self, chat):
        """The chat as the signed-in person sees it (name, isRemind…), kept an hour like names."""
        if self.client is None:
            return {}
        return self.names.get("chatinfo:" + chat, lambda: self.client.get_chat_info(chat)) or {}

    def folded(self, chat):
        """The chat is in 折叠的会话: its feed card sits in a box (parentCardId). None when not known."""
        if self.client is None:
            return None

        def look():
            cards = (self.client.api("feed.PullFeedCardsByIdsRequest", {"cardIds": [chat]}) or {}).get("cards") or {}
            card = cards.get(chat)
            return "" if card is None else ("folded" if int(card.get("parentCardId") or 0) else "open")

        got = self.names.get("feedcard:" + chat, look)
        return None if not got else got == "folded"

    def peer(self, chat, known=""):
        """The other person of a direct chat: their id and name, None for your chat with yourself, ("", "") not known."""
        if known:
            return known, ""
        if chat == self.self_chat:
            return None
        people = self.chatters(chat)
        if not people:
            return "", ""
        others = [(k, v) for k, v in people.items() if k != self.me]
        if not others:
            return None
        uid, (name, *_) = others[0]
        return uid, name

    def dm_tags(self, chat):
        """A direct chat's chat_tags: ["bot"] with a bot, [] with a person, None not known."""
        people = self.chatters(chat)
        if not people:
            return None
        return [TAG_BOT] if any(bot for k, (_, _, bot) in people.items() if k != self.me) else []

    def dm_name(self, chat, peer, sender_name=""):
        """A direct chat's name as Feishu shows it: the other person, or you with （我）; their short id when unknown."""
        if peer is None:
            me = self.user_name(self.me, chat) or "我自己"
            return me if me == "我自己" else "%s（我）" % me
        uid, name = peer
        name = sender_name or name or (self.user_name(uid, chat) if uid else "")
        return name or "私聊 " + (uid or chat)[-6:]

    def user_pictures(self, chat, uids):
        """Read avatars, filling both profile caches for anyone not yet known."""
        names = self.names
        self.cache_chat_profiles(chat, (u for u in uids if names.peek("pic:" + u) is None))
        return {u: names.peek("pic:" + u) or "" for u in uids}

    def cache_chat_profiles(self, chat, uids):
        with self._mu:
            names, client = self.names, self.client
        if client is None:
            return
        for batch, people in self.chat_profile_batches(client, chat, uids):
            for uid in batch:
                person = people.get(uid)
                if not person:
                    continue
                if "type" in person:
                    names.put("sender_type:" + uid, person["type"])
                picture = picture_url(person.get("avatar") or {})
                if picture or names.peek("pic:" + uid) is None:
                    names.put("pic:" + uid, picture)
                name = person.get("localizedName") or person.get("name")
                if name and not names.peek("user:" + uid):
                    names.put("user:" + uid, name)

    @staticmethod
    def chat_profile_batches(client, chat, uids):
        want = sorted({uid for uid in uids if lark_inbox.raw_id(uid)}, key=int)
        for i in range(0, len(want), CHATTER_BATCH):
            batch = want[i:i + CHATTER_BATCH]
            try:
                result = client.api("chats.PullChatChattersByIDsRequest",
                                    {"chatId": chat, "chatterIds": [int(uid) for uid in batch], "needChatters": True}) or {}
                if result.get("status"):
                    raise ValueError("gateway status %s" % result["status"])
            except Exception as e:
                log.warning("chat profiles in %s: %s", chat, e)
                continue
            yield batch, {str(uid): person for uid, person in (result.get("chatters") or {}).items()}

    def user_name(self, uid, chat):
        if not uid or self.client is None:
            return ""
        return self.names.get("user:" + uid, lambda: self.client.get_user_name(uid, chat or self.self_chat or "0"))

    def _download(self, msg):
        """The message's picture or file, up to MEDIA_MOST, as a blob; None when it can't be had."""
        M, data, auth = self.U.media, msg.get("content_data") or {}, self.client.auth
        try:
            url = M.message_resource_url(msg["msg_id"], M.extract_resource_key(msg.get("msg_type", 0), data),
                                         msg["chat_id"], host=auth.region.file_host)
            buf, mime = M.download(auth, url, max_bytes=MEDIA_MOST)
        except Exception as e:
            log.warning("download %s: %s", msg.get("msg_id"), e)
            return None
        name = data.get("name") or ("%s.png" % msg.get("msg_id") if msg.get("msg_type") == MSG_IMAGE else "")
        return {"name": name, "mime": (mime or "application/octet-stream").split(";")[0],
                "data": base64.b64encode(buf).decode()}

    # Sending.

    def personal_account(self):
        client = self.client
        return self._personal_account(client)

    def _personal_account(self, client):
        user = client.auth.user_id if client is not None else ""
        return f"{self.region}:{user}" if user else ""

    def verify_bot_dm(self, account, chat, code):
        if not (account and self.personal_account() == account and chat.isdigit() and code):
            return False
        if self.chat_info(chat).get("type") != CHAT_P2P or chat == self.self_chat:
            return False
        people = self.chatters(chat)
        peers = [entry for uid, entry in people.items() if uid != self.me]
        if len(peers) != 1 or not peers[0][2]:
            return False
        self.history.invalidate(chat)
        self.native_inbox.invalidate(chat)
        rows = self.inbox_recent(chat).get("messages", [])
        return self.personal_account() == account and any(
            row.get("chat_id") == chat and row.get("owner") is True
            and row.get("sender") == self.me and row.get("text") == code for row in rows)

    def post_bot_dm_text(self, account, chat, text):
        client = self.client
        if not (account and self._personal_account(client) == account and chat.isdigit() and text):
            raise NotSent("飞书本人账号或私聊已变更")
        U = self.U
        packet = U.builders.build_send_message_packet(text, chat, U.ids.generate_long_request_id())
        req = U.P.PutMessageRequest()
        req.ParseFromString(packet.payload)
        self._record_own_cid(req.cid)
        return self._put(packet, client=client)

    def post(self, chat, markdown, footer="", reply_to="", reply_mode=""):
        """Sends a post; its message id. Raises NotSent or Unsure."""
        if self.client is None:
            raise NotSent("没有登录")
        if str(chat).startswith(DOC_CHAT):
            raise NotSent("文档评论暂时只收不回")
        U = self.U
        req = U.L.messages.PutMessageRequest()
        req.type = richtext.MSG_POST
        req.chatId = str(chat)
        req.cid = U.ids.generate_request_cid()
        req.isNotified = True
        req.version = 1
        req.content.richText.CopyFrom(richtext.build(U.L, markdown, footer))
        if reply_to or reply_mode:
            try:
                if reply_mode:
                    self.native_inbox.prepare_reply(req, chat, reply_to, reply_mode)
                else:
                    with self._mu:
                        cached = self.recent.get(reply_to)
                    if cached is None:
                        self.native_inbox.prepare_reply(req, chat, reply_to, "comment")
                        req.parentId = req.rootId
                    else:
                        req.rootId = req.parentId = cached[0] or reply_to
                        # A topic group takes the reply without isReplyInThread.
                        req.isReplyInThread = not self.client.is_thread_chat(chat)
            except Exception as e:
                raise NotSent(str(e)) from e
        self._record_own_cid(req.cid)
        try:
            return self._put(U.builders.wrap_packet(CMD_PUT_MESSAGE, req, U.ids.generate_long_request_id()))
        finally:
            if reply_mode:
                self.history.invalidate(chat)
                self.native_inbox.invalidate(chat)

    def _record_own_cid(self, cid):
        with self._mu:
            self.own_cids[cid] = True
            while len(self.own_cids) > RECENT_MOST:
                self.own_cids.popitem(last=False)

    def inbox_recent(self, chat, before=""):
        return self.native_inbox.recent(chat, before)

    def inbox_lark_action(self, params):
        return self.native_inbox.action(params)

    def _quick(self, msg, got):
        """Your own request is marked before Collie hears of it: nothing to ask, the trigger word is enough."""
        if not self.trigger or not self.me or str(msg.get("from_id") or "") != self.me:
            return
        # Group requests wait for the hub's routing decision.
        if self.defer_group and msg.get("chat_type") != CHAT_P2P:
            return
        if msg.get("msg_type") not in (richtext.MSG_POST, MSG_TEXT):
            return
        with self._mu:
            echo = bool(msg.get("cid")) and msg["cid"] in self.own_cids
        at = int(msg.get("create_time") or 0)
        at = at / 1000 if at > 10 ** 12 else at
        # Only what Collie will take: not ignored by 来源策略, not this adapter's own post, not history.
        if self.ignored or echo or not at or time.time() - at > REQUEST_FRESH:
            return
        text, mention = self._written(self.me, msg.get("content_data") or {})
        if mention or is_request(text, self.trigger):
            self.mark_working(str(msg["msg_id"]), got)

    def inbox_action(self, params):
        """Runs a card button/menu/picker callback or calendar RSVP as the signed-in person."""
        if self.client is None:
            raise NotSent("没有登录")
        return actions.execute(
            self,
            params.get("chat_id") or "",
            params.get("message_id") or "",
            params.get("action_id") or "",
            kind=params.get("kind") or "",
            value=params.get("value") or "",
            params=params.get("params") or {},
        )

    def emojis(self):
        """Emoji key -> (zh-CN label, CDN https URL), kept a day; {} when unavailable."""
        with self._emoji_lock:
            return self._load_emojis()

    def _load_emojis(self):
        with self._mu:
            client, cached = self.client, self._emojis
        if client is None:
            return {}
        if cached and time.monotonic() < cached[0]:
            return cached[1]
        try:
            resp = client.api("reactions.PullEmojiResourcesV2Request", {"needUserTenantResources": True}) or {}
        except Exception as e:
            log.warning("emoji resources: %s", e)
            return cached[1] if cached else {}
        out = {}
        for s in resp.get("emojiResourceSet") or []:
            for item in s.get("emojiResources") or []:
                key = item.get("key") or ""
                if not key or item.get("isDeleted"):
                    continue
                i18n_t = item.get("i18nText") or {}
                label = (i18n_t.get("i18nTexts") or {}).get("zh-CN") or i18n_t.get("defaultText") or key
                i18n_i = item.get("i18nImages") or {}
                imgs = i18n_i.get("i18nImage") or {}
                img_key = ((imgs.get("zh-CN") or {}).get("key") or (i18n_i.get("defaultImage") or {}).get("key")
                           or item.get("imageKey") or "")
                url = ""
                if img_key and self.region == "feishu":
                    url = (FEISHU_EMOJI if "." in img_key else FEISHU_CUSTOM_EMOJI) % img_key
                out[key] = (label, url)
        with self._mu:
            if client is self.client:
                self._emojis = (time.monotonic() + EMOJI_TTL, out)
        return out

    def describe_message(self, msg, forwards=None):
        locale = "zh_CN"
        if msg.get("msg_type") == forward_view.MERGE_FORWARD:
            auth = getattr(self.client, "auth", None)
            region = getattr(auth, "region", None) or self.U.region.get_region(self.region)
            locale = region.locale
        view, preview = message_view.describe(self.U, msg, emojis=self.emojis, me=self.me, locale=locale)
        if view and view["kind"] == "forward":
            chat, entries = forward_view.snapshot_authors(msg, view, picture_url, locale)
            if forwards is None:
                self.fill_forward_authors({chat: entries})
            else:
                forwards.setdefault(chat, []).extend(entries)
        return view, preview

    def fill_forward_authors(self, forwards):
        if forwards:
            forward_view.authors(self, forwards, picture_url)

    def _written(self, sender, data):
        """A text or post message's text as Collie gets it, and whether it @-mentions you as a request (the @ then taken out)."""
        rich = data.get("richText") or {}
        mention = self._self_mention(sender, rich)
        text = richtext.to_text(self.U.L, rich, drop_at=self.me if mention else "", emojis=self.emojis).strip() or data.get("text", "")
        if data.get("title"):
            text = "**%s**\n%s" % (data["title"], text)
        return text, mention

    def _at_me(self, data):
        """Someone @-mentions you, or everyone."""
        users = richtext.at_users(self.U.L, data.get("richText") or {})
        return bool(self.me) and self.me in users or AT_ALL in users

    def _self_mention(self, sender, rich):
        """Your own message @-mentioning yourself is a request too (the switch @自己唤起)."""
        return self.self_mention and bool(self.me) and sender == self.me and self.me in richtext.at_users(self.U.L, rich)

    def mark_working(self, message_id, got=None):
        """The 在做了 reaction, once a message, off the caller's thread; times logged."""
        with self._mu:
            if message_id in self.marked:
                return
            self.marked[message_id] = True
            while len(self.marked) > RECENT_MOST:
                self.marked.popitem(last=False)
        queued = time.monotonic()

        def put():
            start = time.monotonic()
            try:
                self.react(message_id)
            except Exception as e:
                log.warning("reaction on %s: %s", message_id, e)
                return
            since = "" if got is None else " %.1fms after the push came," % ((start - got) * 1000)
            log.info("working %s:%s request sent %.1fms after it was queued, Feishu answered in %.0fms",
                     message_id, since, (start - queued) * 1000, (time.monotonic() - start) * 1000)

        self._react_pool.submit(put)

    def react(self, message_id, key=WORKING_REACTION):
        """Puts a reaction on a message, as the signed-in person."""
        if self.client is None:
            raise NotSent("没有登录")
        if str(message_id).startswith(DOC_CHAT):
            return  # a document comment is not a message
        self.client.api("reactions.PutReactionRequest", {"messageId": str(message_id), "reactionType": key})

    def _put(self, packet, client=None):
        import requests

        try:
            # Upstream's own sender only knows plain text; its gateway call is what carries a post.
            content = (client if client is not None else self.client)._gateway_post(packet)
        except requests.exceptions.ConnectTimeout as e:
            raise NotSent("连不上飞书：%s" % e)
        except requests.exceptions.HTTPError as e:
            code = e.response.status_code if e.response is not None else 0
            if 400 <= code < 500:
                raise NotSent("飞书拒收（HTTP %d）" % code)
            raise Unsure("飞书答 HTTP %d，可能已经发出" % code)
        except requests.exceptions.ConnectionError as e:
            if "NewConnectionError" in str(e) or "NameResolution" in str(e):
                raise NotSent("连不上飞书：%s" % e)
            raise Unsure("连接中断，可能已经发出：%s" % e)
        except Exception as e:
            raise Unsure("没收到飞书的答复，可能已经发出：%s" % e)
        pkt = self.U.P.Packet()
        try:
            pkt.ParseFromString(content)
        except Exception:
            raise Unsure("飞书的答复读不懂，可能已经发出")
        if pkt.status and not pkt.payload:
            raise NotSent("飞书拒收（status %d）" % pkt.status)
        try:
            mid = self.U.builders.decode_put_message_response(content)
        except Exception:
            mid = ""
        if not mid:
            raise Unsure("飞书收下了但没给消息 id，可能已经发出")
        return mid

