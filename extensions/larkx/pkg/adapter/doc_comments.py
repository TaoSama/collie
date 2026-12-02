"""Docx comments use the user-authorized Drive APIs, separately from Doc Feed."""
import json
import re
from concurrent.futures import ThreadPoolExecutor
from urllib.parse import urlsplit

import peer

MAX_CONTEXT = 1200
MAX_REPLY_TEXT = 4000
MAX_LINK_URL = 2048
ID = re.compile(r"[A-Za-z0-9_-]{1,128}\Z")
VIEWS = ((False, False), (False, True), (True, False), (True, True))
PERMISSION_CODES = {99991663, 99991668, 1061004, 1061073}

SCOPE_CREATE = "docs:document.comment:create"
SCOPE_UPDATE = "docs:document.comment:update"
SCOPE_DOCX = "docx:document:readonly"


def _bool(value):
    return "true" if value else "false"


def _web_url(value):
    if not isinstance(value, str) or len(value) > MAX_LINK_URL:
        return ""
    if re.search(r"[\s\x00-\x1f\x7f-\x9f\ufeff]", value):
        return ""
    try:
        url = urlsplit(value)
        if url.scheme in ("https", "http") and url.hostname and url.username is None:
            return value
    except ValueError:
        return ""
    return ""


def _text(elements):
    parts = []
    remaining = MAX_REPLY_TEXT
    for part in elements or ():
        url = ""
        kind = part.get("type")
        if kind == "text_run":
            text = (part.get("text_run") or {}).get("text") or ""
        elif kind == "person":
            text = "@" + ((part.get("person") or {}).get("name") or "成员")
        elif kind == "image":
            text = "[图片]"
        elif kind == "docs_link":
            link = part.get("docs_link") or {}
            url = _web_url(link.get("url"))
            text = link.get("title") or link.get("text") or url or "文档链接不可用"
        else:
            continue
        if not text:
            continue
        segment = {"text": text[:remaining]}
        if url:
            segment["url"] = url
        parts.append(segment)
        remaining -= len(segment["text"])
        if not remaining:
            break
    return "".join(part["text"] for part in parts), parts if any("url" in part for part in parts) else []


def _block_text(elements):
    bits = []
    for part in elements:
        if "text_run" in part:
            bits.append((part["text_run"] or {}).get("content") or "")
        elif "mention_user" in part:
            bits.append("@成员")
        elif "mention_doc" in part:
            bits.append((part["mention_doc"] or {}).get("title") or "[文档链接]")
    return "".join(bits)


def _reply(item, identity):
    user = item.get("user_id") or ""
    elements = (item.get("content") or {}).get("elements") or []
    at_me = any(element.get("type") == "person" and (element.get("person") or {}).get("user_id") in identity["ids"]
                for element in elements)
    text, parts = _text(elements)
    return {"id": str(item.get("reply_id") or ""), "author": item.get("user_name") or (
                identity["name"] if user and user in identity["ids"] else "文档成员"),
            "text": text, "parts": parts, "at_me": at_me,
            "at": int(item.get("create_time") or 0),
            "mine": bool(user and user in identity["ids"])}


def _block_id(item, token):
    raw = (item.get("relation") or {}).get("relation") or "{}"
    try:
        relation = json.loads(raw) if isinstance(raw, str) else raw
        position = relation.get("positionInfo") or {}
        if any(position.get(key) and position[key] != token for key in ("documentID", "documentId", "docToken")):
            return ""
        block = position.get("blockID") or ""
        return block if ID.fullmatch(block) else ""
    except (ValueError, TypeError, AttributeError):
        return ""


def _comment(item, token, identity):
    inner = item.get("reply_list") or {}
    replies = [_reply(row, identity) for row in inner.get("replies") or inner.get("items") or []]
    replies = sorted((reply for reply in replies if reply["id"]), key=lambda reply: reply["at"])
    quote = item.get("quote") or ""
    title = " ".join(quote.split()) or (" ".join(replies[0]["text"].split()) if replies else "文档评论")
    return {"id": str(item["comment_id"]), "title": title[:32], "quote": quote[:4000],
            "block": _block_id(item, token), "whole": bool(item.get("is_whole")),
            "solved": bool(item.get("is_solved")), "replies": replies,
            "next": (item.get("page_token") or inner.get("page_token") or "")
            if item.get("has_more", inner.get("has_more")) else ""}


class OpenDocs:
    def __init__(self, region, token, request=None):
        self.host = "https://open.larksuite.com" if region == "lark" else "https://open.feishu.cn"
        self.token = token
        if request is None:
            import requests
            request = requests.request
        self.request = request

    def api(self, method, path, params=None, body=None, writing=False):
        if not self.token:
            raise peer.Error("oauth_required", "连接飞书用户授权后可查看评论详情")
        try:
            response = self.request(method, self.host + "/open-apis" + path, params=params, json=body,
                                    headers={"Authorization": "Bearer " + self.token},
                                    allow_redirects=False, timeout=(4, 7))
            result = response.json()
        except (OSError, ValueError) as exc:
            code = "uncertain" if writing else "unavailable"
            raise peer.Error(code, "暂未确认写入结果，请到飞书查看" if writing else "暂时无法读取飞书文档") from exc
        if not isinstance(result, dict):
            raise peer.Error("uncertain" if writing else "unavailable", "飞书返回了无法识别的响应")
        code = result.get("code")
        if response.status_code == 401 or code in (99991661, 99991664, 99991677):
            raise peer.Error("oauth_required", "飞书用户授权已失效")
        if response.status_code == 403 or code in PERMISSION_CODES:
            raise peer.Error("permission", "当前账号没有这个文档或评论的操作权限")
        if response.status_code == 404 or code in (1061003, 1062507):
            raise peer.Error("missing", "文档或评论已不可用")
        if not 200 <= response.status_code < 300 or code != 0:
            unknown = writing and (response.status_code >= 500 or code is None)
            raise peer.Error("uncertain" if unknown else "unavailable",
                             "暂未确认写入结果，请到飞书查看" if unknown else "飞书暂时无法完成此操作")
        return result.get("data") or {}

    def profile(self):
        return self.api("GET", "/authen/v1/user_info")

    def identity(self, subject, scopes):
        profile = self.profile()
        if not subject or profile.get("open_id") != subject:
            raise peer.Error("account_mismatch", "文档授权与已绑定的账号不一致")
        return {"name": profile.get("name") or "当前飞书账号",
                "ids": {value for value in (subject, profile.get("user_id"), profile.get("union_id")) if value},
                "can_reply": SCOPE_CREATE in scopes, "can_resolve": SCOPE_UPDATE in scopes,
                "can_context": SCOPE_DOCX in scopes}

    @staticmethod
    def _query(**extra):
        return {"file_type": "docx", "user_id_type": "open_id", **extra}

    def list(self, token, cursor, identity):
        if cursor:
            try:
                cursors = json.loads(cursor)
                if not isinstance(cursors, list) or len(cursors) != len(VIEWS) or not all(
                        value is None or isinstance(value, str) for value in cursors):
                    raise ValueError("invalid cursor")
            except ValueError as exc:
                raise peer.Error("invalid_params", "评论分页位置无效") from exc
        else:
            cursors = [""] * len(VIEWS)

        def page(view, last):
            if last is None:
                return {}, None, None
            whole, solved = view
            params = self._query(page_size=12, need_relation="true", is_whole=_bool(whole), is_solved=_bool(solved))
            if last:
                params["page_token"] = last
            try:
                data = self.api("GET", self._path(token), params)
                following = (data.get("page_token") or None) if data.get("has_more") else None
                return data, following, None
            except peer.Error as exc:
                return {}, last, exc

        comments, next_page, failures = {}, [], []
        with ThreadPoolExecutor(max_workers=len(VIEWS)) as pool:
            for data, following, error in pool.map(page, VIEWS, cursors):
                next_page.append(following)
                if error is not None:
                    failures.append(error)
                for item in data.get("items") or []:
                    if item.get("comment_id"):
                        comments[item["comment_id"]] = _comment(item, token, identity)
        if failures and len(failures) == sum(last is not None for last in cursors):
            raise failures[0]
        ordered = sorted(comments.values(), key=lambda item: max((r["at"] for r in item["replies"]), default=0), reverse=True)
        return {"comments": ordered, "status": "partial" if failures else "ok",
                "next": json.dumps(next_page) if any(last is not None for last in next_page) else ""}

    @staticmethod
    def _path(token, comment=""):
        return f"/drive/v1/files/{token}/comments" + ("/" + comment if comment else "")

    def comment(self, token, comment, identity):
        path = self._path(token) + "/batch_query"
        body = {"comment_ids": [comment]}
        data = self.api("POST", path, self._query(need_relation="true"), body)
        for item in data.get("items", []):
            if item.get("comment_id") == comment:
                return _comment(item, token, identity)
        raise peer.Error("missing", "这条评论已不可用")

    def replies(self, token, comment, cursor, identity):
        params = self._query(page_size=50)
        if cursor:
            params["page_token"] = cursor
        data = self.api("GET", self._path(token, comment) + "/replies", params)
        return {"replies": [_reply(row, identity) for row in data.get("items", [])],
                "next": data.get("page_token", "") if data.get("has_more") else ""}

    def context(self, token, thread):
        block = thread["block"]
        if not block:
            raise peer.Error("no_context", "这条评论没有可校验的选区位置")
        base = f"/docx/v1/documents/{token}/blocks/"

        def get(block_id):
            item = self.api("GET", base + block_id).get("block") or {}
            return item if item.get("block_id") == block_id else {}

        anchor = get(block)
        if not anchor:
            raise peer.Error("no_context", "文档里的原位置已不可用")
        parent_id = anchor.get("parent_id") or ""
        block_ids = [block]
        if ID.fullmatch(parent_id):
            siblings = get(parent_id).get("children") or []
            if block in siblings:
                index = siblings.index(block)
                block_ids = [part for part in siblings[max(index - 1, 0):index + 2] if ID.fullmatch(part)]
        excerpts = []
        for part in block_ids:
            entry = anchor if part == block else get(part)
            if entry and entry.get("parent_id") == anchor.get("parent_id"):
                text = next((_block_text(node.get("elements")) for node in entry.values()
                             if isinstance(node, dict) and node.get("elements")), "")
                if text:
                    excerpts.append(text[:MAX_CONTEXT])
        if not excerpts:
            raise peer.Error("no_context", "文档的这一处没有可读取的文字")
        return excerpts

    def reply(self, token, comment, text, identity):
        data = self.api("POST", self._path(token, comment) + "/replies", self._query(),
                        {"content": {"elements": [{"type": "text_run", "text_run": {"text": text}}]}}, writing=True)
        reply = _reply(data.get("reply") or data, identity)
        if not reply["id"]:
            raise peer.Error("uncertain", "未收到飞书回复回执，请到飞书确认")
        reply["author"], reply["text"], reply["mine"] = identity["name"], reply["text"] or text, True
        return reply

    def resolve(self, token, comment, solved, identity):
        self.api("PATCH", self._path(token, comment), self._query(), {"is_solved": solved}, writing=True)
        if self.comment(token, comment, identity)["solved"] != solved:
            raise peer.Error("uncertain", "暂未确认评论状态，请到飞书查看")
        return {"solved": solved}
