"""Convert the comment service payload into inbox threads."""
import json
from html.parser import HTMLParser

from doc_comments import ID, MAX_REPLY_TEXT, _block_id, _web_url


def _mapping(value):
    return value if isinstance(value, dict) else {}


def _records(value):
    if isinstance(value, dict):
        return ((key, row) for key, row in value.items() if isinstance(row, dict))
    if isinstance(value, list):
        return (("", row) for row in value if isinstance(row, dict))
    return ()


def _users(data):
    return _mapping(_mapping(data.get("entities")).get("users") or data.get("users"))


def _aliases(key, user):
    return {str(value) for value in (key, user.get("id"), user.get("uid"), user.get("suid")) if value}


def _name(user):
    for field in ("display_name", "name", "cn_name", "en_name"):
        name = user.get(field)
        while isinstance(name, dict):
            name = name.get("value")
        if isinstance(name, str) and name:
            return name
    return ""


class _Body(HTMLParser):
    def __init__(self, ids):
        super().__init__(convert_charrefs=True)
        self.ids = ids
        self.parts = []
        self.mention = None
        self.at_me = False
        self.remaining = MAX_REPLY_TEXT

    def handle_starttag(self, tag, attrs):
        if tag == "at" and self.mention is None:
            self.mention = (dict(attrs), [])
        elif tag == "br":
            self.handle_data("\n")

    def handle_endtag(self, tag):
        if tag != "at" or self.mention is None:
            return
        attrs, bits = self.mention
        self.mention = None
        title = "".join(bits)
        url = _web_url(attrs.get("href"))
        if not attrs.get("href") and attrs.get("type") == "0":
            self.at_me |= attrs.get("token") in self.ids
            title = "@" + (title.lstrip("@") or "成员")
        self._append(title or url, url)

    def handle_data(self, data):
        if self.mention is None:
            self._append(data)
        else:
            self.mention[1].append(data)

    def _append(self, text, url=""):
        text = text[:self.remaining]
        if text:
            self.parts.append({"text": text, "url": url} if url else {"text": text})
            self.remaining -= len(text)


def body(text, ids):
    parser = _Body(ids)
    parser.feed(text)
    parser.close()
    parser.handle_endtag("at")
    parts = parser.parts
    return "".join(part["text"] for part in parts), parts if any("url" in part for part in parts) else [], parser.at_me


def _block(item, token):
    raw = item.get("position")
    try:
        position = _mapping(json.loads(raw) if isinstance(raw, str) and raw else raw)
    except ValueError:
        return ""
    block = _block_id({"relation": {"relation": position if "positionInfo" in position else
                                   {"positionInfo": position}}}, token)
    return block or _block_id(item, token)


def _number(value):
    try:
        return int(value or 0)
    except (TypeError, ValueError):
        return 0


def _reply(row, rid, ids, users, include_author_id):
    uid = "" if row.get("author_conflict") else str(row.get("user_id") or "")
    text, parts, at_me = body(str(row.get("content") or ""), ids)
    stamp = _number(row.get("create_timestamp"))
    reply = {"id": rid, "author": users.get(uid) or "文档成员", "text": text, "parts": parts,
             "at_me": at_me, "mine": uid in ids, "at": stamp // 1000 if stamp >= 10**12 else stamp}
    if include_author_id:
        reply["author_id"] = uid
    return reply


def _present(fields):
    return {key: value for key, value in fields.items() if value is not None and value != ""}


def threads(public, private, token, identity, include_author_id=False):
    aliases, names, merged = set(identity["ids"]), {}, {}
    user_table = {**_users(public), **_users(_mapping(private))}
    for key, user in _records(user_table):
        group = _aliases(key, user)
        if group & identity["ids"]:
            aliases.update(group)
        names.update(dict.fromkeys(group, _name(user)))
    for rows in (public.get("comments"), _mapping(private).get("comments", private)):
        for key, item in _records(rows):
            cid = str(item.get("comment_id") or key)
            if not ID.fullmatch(cid) or not {"comment_id", "comment_list"}.intersection(item):
                continue
            previous, replies = merged.get(cid, ({}, {}))
            for rkey, row in _records(item.get("comment_list")):
                rid = str(row.get("reply_id") or rkey)
                if ID.fullmatch(rid):
                    prior = replies.get(rid, {})
                    before, after = prior.get("user_id"), row.get("user_id")
                    merged_reply = {**prior, **_present(row)}
                    if before and after and str(before) != str(after):
                        merged_reply["author_conflict"] = True
                    replies[rid] = merged_reply
            merged[cid] = ({**previous, **_present(item)}, replies)
    result = []
    for cid, (item, rows) in merged.items():
        replies = sorted((_reply(row, rid, aliases, names, include_author_id) for rid, row in rows.items()), key=lambda row: row["at"])
        quote = str(item.get("quote") or "")
        title = " ".join(quote.split()) or (" ".join(replies[0]["text"].split()) if replies else "")
        result.append({"id": cid, "title": title[:32] or "文档评论", "quote": quote[:4000], "block": _block(item, token),
                       "whole": bool(_number(item.get("is_whole"))), "solved": bool(_number(item.get("finish"))),
                       "replies": replies})
    return sorted(result, key=lambda item: max((row["at"] for row in item["replies"]), default=0), reverse=True)
