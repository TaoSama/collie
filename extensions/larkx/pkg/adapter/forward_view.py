"""Display data for the messages carried by a Feishu merged forward."""

import logging

import richtext
from lark_inbox import raw_id

log = logging.getLogger("larkx")
MERGE_FORWARD = 11
ENTRY_LIMIT = 20
ENTRY_TEXT_LIMIT = 12000


def _localized(names, locale):
    names = {k.lower().replace("-", "_"): v for k, v in (names or {}).items() if v}
    return names.get(locale.lower().replace("-", "_")) or next(iter(names.values()), "")


def _body(U, message, emojis):
    # message_view delegates merged forwards here, so defer the import.
    import message_view

    kind = U.decoders.enum_to_int(message.get("type", 0))
    M = U.L.entities.Message
    if kind == M.MERGE_FORWARD:
        return "[合并转发]", None
    msg = message_view.decode(U, message)
    summary, data = msg["content"], msg["content_data"]
    view, _ = message_view.describe(U, msg, emojis=emojis) if kind in (M.POST, M.TEXT, M.IMAGE, M.STICKER) else (None, "")
    if kind in (M.POST, M.TEXT):
        body = richtext.to_text(U.L, data.get("richText") or {}, emojis=emojis) or data.get("text") or ""
        title = data.get("title") or ""
        return "\n".join(t for t in (title, body) if t).strip() or summary, view
    if kind in (M.IMAGE, M.STICKER, M.MEDIA):
        return {M.IMAGE: "[图片]", M.STICKER: "[表情包]", M.MEDIA: "[视频]"}[kind], view
    if kind == M.FILE:
        return ("[文件] " + (data.get("name") or "")).rstrip(), None
    if kind == M.CARD:
        head = data.get("cardHeader") or {}
        title = head.get("title") or head.get("mainTitle") or data.get("cardDesc") or ""
        return ("[卡片] " + title).rstrip(), None
    return summary, None


def render(U, data, emojis=None, locale="zh_CN"):
    messages = data.get("messages") or []
    if not messages:
        return None
    thread = data.get("thread") or {}
    is_topic = bool(thread or data.get("i18nThreadTitle"))
    root = raw_id(thread.get("rootMessageId"))
    if root:
        messages = sorted(messages, key=lambda m: str(m.get("id")) != root)
    group = data.get("groupChatName") or ""
    if not group and data.get("p2pCreatorName") and data.get("p2pPartnerName"):
        group = "%s与%s的会话" % (data["p2pCreatorName"], data["p2pPartnerName"])
    entries = []
    for m in messages[:ENTRY_LIMIT]:
        anonymous = m.get("anonymousInfo") or {}
        owner = thread.get("ownerId") if root and str(m.get("id")) == root else ""
        sender = anonymous.get("anonymousChatterId") if anonymous.get("isAnonymous") else m.get("fromId") or owner
        text, view = _body(U, m, emojis)
        entry = dict(sender=raw_id(sender), anonymous=bool(anonymous.get("isAnonymous")), text=text[:ENTRY_TEXT_LIMIT])
        if view and view.get("nodes"):
            entry["view"] = view
        entries.append(entry)
    title = thread.get("topic") or _localized(data.get("i18nThreadTitle"), locale)
    return dict(kind="forward", title=title, subtitle=group,
                forward=dict(type="topic" if is_topic else "messages", count=len(messages), entries=entries))


def authors(adapter, msg, view, picture_url, locale):
    data = msg["content_data"]
    entries = view["forward"]["entries"]
    chatters = data.get("chatters") or {}
    thread = data.get("thread") or {}
    first = (data.get("messages") or [{}])[0]
    chat = (raw_id(data.get("originChatId")) or raw_id(thread.get("channelId"))
            or raw_id(first.get("chatId") or first.get("channelId")) or str(msg.get("chat_id") or ""))
    for entry in entries:
        uid = entry["sender"]
        chatter = chatters.get(uid) or {}
        name = _localized(chatter.get("i18nName"), locale) or chatter.get("name") or ""
        if entry.pop("anonymous") or chatter.get("isAnonymous"):
            entry["sender"] = ""  # Keep the snapshot's anonymous identity.
        elif not name and uid and uid == raw_id(data.get("p2pCreatorUserId")):
            name = _localized(data.get("creatorI18nNames"), locale) or data.get("p2pCreatorName") or ""
        elif not name and uid and uid == raw_id(data.get("p2pPartnerUserId")):
            name = _localized(data.get("partnerI18nNames"), locale) or data.get("p2pPartnerName") or ""
        entry["sender_name"] = name
        entry["sender_avatar"] = picture_url(chatter.get("avatar") or {}) or picture_url({"origin": chatter.get("avatarEntity")})
    _lookup_authors(adapter, chat, entries, picture_url)
    for entry in entries:
        entry.pop("sender")


def _lookup_authors(adapter, chat, entries, picture_url):
    with adapter._mu:
        names, client = adapter.names, adapter.client
    want = set()
    for entry in entries:
        uid = entry["sender"]
        if not uid:
            continue
        name, picture = names.peek("user:" + uid), names.peek("pic:" + uid)
        entry["sender_name"] = entry["sender_name"] or name or ""
        entry["sender_avatar"] = entry["sender_avatar"] or picture or ""
        missing_name = not entry["sender_name"] and name is None
        missing_picture = not entry["sender_avatar"] and picture is None
        if (missing_name or missing_picture) and names.peek("forward-miss:" + chat + ":" + uid) is None:
            want.add(uid)
    if not want or client is None:
        return
    try:
        response = client.api("chats.PullChatChattersByIDsRequest", {
            "chatId": chat, "chatterIds": sorted(map(int, want)), "needChatters": True,
        }) or {}
        if response.get("status"):
            raise ValueError("飞书未能返回转发作者")
    except Exception as e:
        log.warning("forwarded authors in %s: %s", chat, e)
        return
    people = {str(uid): person for uid, person in (response.get("chatters") or {}).items()}
    for entry in entries:
        uid = entry["sender"]
        person = people.get(uid) or {}
        name = person.get("localizedName") or person.get("name")
        picture = picture_url(person.get("avatar") or {})
        if name and not entry["sender_name"]:
            entry["sender_name"] = names.get("user:" + uid, lambda: name) or name
        if picture and not entry["sender_avatar"]:
            entry["sender_avatar"] = names.get("pic:" + uid, lambda: picture) or picture
        if uid in want and not (entry["sender_name"] and entry["sender_avatar"]):
            # A miss in one chat says nothing about the same user in other chats.
            names.get("forward-miss:" + chat + ":" + uid, lambda: True)
