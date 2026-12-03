"""Document comments through the signed-in web session."""
from html import escape

from doc_comments import ID
from doc_web_payload import threads
from doc_web_session import WebSession, document_url
import peer

OBJECT_TYPES = {"doc": 2, "docs": 2, "sheets": 3, "base": 8, "mindnotes": 11, "file": 12, "docx": 22}
WIKI = "wiki"
DOCX = OBJECT_TYPES["docx"]
ADD_REPLY = "comment/reply/add/"
UPDATE_COMMENT = "comment/update/"


class WebDocs:
    def __init__(self, auth, source, name, request=None, user_agent="", csrf_for_host=None):
        url = document_url(source.get("url"))
        if url is None:
            raise peer.Error("invalid_document_url" if source.get("url") else "web_unavailable",
                             "没有可用的文档链接")
        parts = url.path.strip("/").split("/")
        if (len(parts) != 2 or not ID.fullmatch(parts[1])
                or parts[0] not in (*OBJECT_TYPES, WIKI)):
            raise peer.Error("unsupported", "此文档类型请在飞书中查看")
        self.kind, self.token = parts
        self.type = OBJECT_TYPES.get(self.kind)
        self.session = WebSession(auth, url, request, user_agent=user_agent, csrf_for_host=csrf_for_host)
        uid = str(getattr(auth, "user_id", "") or "")
        self.identity = {"name": name or "当前扫码账号", "ids": {uid} if uid else set()}
        self.snapshot = None

    def load(self, include_author_id=False):
        target = self.kind
        if self.type is None:
            node = self.session.api("wiki/v2/tree/get_node/", params={"wiki_token": self.token})
            node = node if isinstance(node, dict) else {}
            if isinstance(node.get("node"), dict):
                node = node["node"]
            kind = str(node.get("obj_type") or "")
            self.token = str(node.get("obj_token") or "")
            target = next((name for name, value in OBJECT_TYPES.items() if str(value) == kind), "")
            if not target or not ID.fullmatch(self.token):
                raise peer.Error("unsupported", "此知识库页面的文档类型无法读取评论")
            self.type = OBJECT_TYPES[target]
        elif self.kind == WIKI:
            target = self.target["kind"]
        self.target = {"type": self.type, "token": self.token, "kind": target}
        public = self.session.api("broadcast/get_init_data/", params={
            "obj_type": self.type, "obj_token": self.token, "data_type": "COMMENT",
        })
        if isinstance(public, dict) and isinstance(public.get("data"), dict):
            public = public["data"]
        if not isinstance(public, dict) or "comments" not in public or (
                public["comments"] is not None and not isinstance(public["comments"], (dict, list))):
            raise peer.Error("web_unavailable", "未收到可识别的文档评论")
        private, status = None, "ok"
        if self.type == DOCX:
            try:
                private = self.session.api("comment/all/", form={"obj_type": self.type, "token": self.token, "biz_type": 0})
                if not isinstance(private, (dict, list)):
                    status = "partial"
            except peer.Error:
                status = "partial"
        comments = threads(public, private, self.token, self.identity, include_author_id,
                           feishu="feishu.cn" in self.session.domains)
        self.snapshot = {"comments": comments, "status": status, "next": ""}
        if self.kind == WIKI:
            self.snapshot["target_type"] = target
        can_reply = self.session.can_write(ADD_REPLY)
        self.identity.update({"can_reply": can_reply, "can_reply_whole": can_reply,
                              "can_resolve": self.session.can_write(UPDATE_COMMENT)})
        return self.identity

    def list(self, token, cursor, identity):
        return self.snapshot

    def comment(self, token, cid, identity):
        for row in self.snapshot["comments"]:
            if row["id"] == cid:
                return row
        raise peer.Error("missing", "这条评论已不可用")

    def replies(self, token, cid, cursor, identity):
        return {"replies": self.comment(token, cid, identity)["replies"], "next": ""}

    def _write(self, path, cid, **form):
        data = self.session.api(path, form={"obj_type": self.type, "token": self.token,
                                          "comment_id": cid, "biz_type": 0, **form}, writing=True)
        try:
            self.load()
            if self.snapshot["status"] == "ok":
                return data, self.comment(self.token, cid, self.identity)
        except peer.Error:
            # The service acknowledged the write before this optional refresh failed.
            return data, None
        return data, None

    def reply_result(self, token, cid, text, identity):
        data, thread = self._write(ADD_REPLY, cid, content=escape(text, quote=False))
        record = data if isinstance(data, dict) else {}
        rid = str(record.get("reply_id") or "")
        reply = next((row for row in (thread or {}).get("replies", []) if row["id"] == rid), None)
        if reply is None and ID.fullmatch(rid):
            reply = {"id": rid, "text": text, "author": identity["name"], "mine": True}
        result = {"status": "ok" if thread is not None else "refresh_failed"}
        if thread is not None:
            result["comments"] = [thread]
        if reply is not None:
            result["reply"] = reply
        return result

    def resolve(self, token, cid, solved, identity):
        _, thread = self._write(UPDATE_COMMENT, cid, finish=int(solved))
        if thread is None or thread["solved"] != solved:
            return {"solved": solved, "status": "refresh_failed"}
        return {"solved": solved, "comments": [thread]}
