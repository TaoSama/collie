"""Wires Doc Feed, local OAuth credentials and single-attempt document actions."""
import hashlib
import json
import logging
import os
import re
import threading
import time

import doc_comments
import doc_feed
import doc_draft
import doc_oauth
import peer

log = logging.getLogger("larkx")
READ_BACK = "doc_read_back"
REF_TTL = 7 * 86400


class DocumentInbox:
    def __init__(self, ext, config):
        self.ext = ext
        self.enabled_read = config.get(READ_BACK) is True
        self.oauth = doc_oauth.DocOAuth(self, config.get("doc_app_id"), config.get("doc_app_secret"))
        self.drafts = doc_draft.Drafts()
        self.mu = threading.Lock()
        self.claims = self._read("doc-actions.json")
        self.checkpoints = self._read("doc-checkpoints.json")

    def _read(self, name):
        try:
            with open(os.path.join(self.ext.data, name), encoding="utf-8") as stream:
                if os.fstat(stream.fileno()).st_mode & 0o077:
                    raise OSError("permissions are too broad")
                data = json.load(stream)
                if isinstance(data, dict):
                    return data
                raise ValueError("expected an object")
        except FileNotFoundError:
            return {}
        except (OSError, ValueError) as exc:
            log.warning("document inbox could not load %s: %s", name, type(exc).__name__)
            if name == "doc-actions.json":
                # A damaged receipt ledger cannot safely be treated as empty.
                return None
            return {}

    def _write(self, name, data):
        with self.ext.write_mu:
            self.ext._write_json_locked(os.path.join(self.ext.data, name), data)

    def reconcile(self, backend, stop):
        def receive(event):
            if stop.is_set():
                return False
            try:
                self.ext.peer.call("channel.receive", {"contribution": "larkx", "message": event})
                return True
            except peer.Error as exc:
                log.info("could not deliver document scan page: %s", exc.code)
                return False

        backend.doc_feed.scan(receive, self.checkpoints, lambda data: self._write("doc-checkpoints.json", data), stop)

    def claim(self, ref, digest=""):
        with self.mu:
            if self.claims is None:
                raise peer.Error("state_lost", "文档操作回执不可用，请到飞书核对")
            item = self.claims.get(ref)
            if item:
                if item.get("digest") != digest:
                    raise peer.Error("invalid_params", "操作目标已变更")
                return False, item.get("result")
            records = {key: value for key, value in self.claims.items() if value["at"] >= time.time() - REF_TTL}
            records[ref] = {"at": time.time(), "digest": digest}
            self._write("doc-actions.json", records)
            self.claims = records
            return True, None

    def finish(self, ref, result):
        with self.mu:
            records = {**self.claims, ref: {**self.claims[ref], "result": result}}
            self._write("doc-actions.json", records)
            self.claims = records

    def action(self, backend, request):
        source = request.get("source") or {}
        action = request.get("action")
        account = backend.personal_account()
        if action == "oauth_callback":
            return self.oauth.finish(backend, request.get("ref"), request.get("text"))
        if not account or source.get("account") != account:
            raise peer.Error("account_mismatch", "飞书扫码账号已变更")
        client = getattr(backend, "client", None)
        if client is None:
            raise peer.Error("offline", "飞书暂未连接")
        token, feed_id = source.get("token") or "", source.get("feed_id") or ""
        if not doc_comments.ID.fullmatch(token) or not re.fullmatch(r"[1-9][0-9]{0,19}", feed_id):
            raise peer.Error("invalid_params", "文档标识无效")
        if action in ("generate", "cancel_draft"):
            ref = request.get("ref") or ""
            if not doc_comments.ID.fullmatch(ref):
                raise peer.Error("invalid_params", "草稿标识无效")
            if action == "cancel_draft":
                self.drafts.cancel(ref)
                return {}
            return self.drafts.generate(ref, request.get("text") or "", request.get("draft_context") or "")
        if action == "read":
            if not self.enabled_read:
                raise peer.Error("disabled", "文档已读同步未开启")
            mid = request.get("notice") or ""
            if not re.fullmatch(r"[1-9][0-9]{0,19}", mid) or int(mid) >= 2 ** 63:
                raise peer.Error("invalid_params", "通知标识无效")
            return backend.doc_feed.mark_read(request, client, lambda key: self.claim(key)[0])
        if source.get("type") != doc_feed.DOCX:
            raise peer.Error("unsupported", "此文档类型请在飞书中查看")
        if action == "authorize":
            return self.oauth.authorize(account, source, request.get("text"))
        access_token, subject, scopes = self.oauth.use(account)
        docs = doc_comments.OpenDocs(self.ext.region, access_token)
        identity = docs.identity(subject, scopes)
        return self._comments(backend, account, docs, token, identity, request)

    def _comments(self, backend, account, docs, token, identity, req):
        action, cid = req["action"], req.get("comment") or ""
        caps = {key: identity[key] for key in ("can_reply", "can_resolve", "can_context")}
        if action == "list":
            return {**docs.list(token, req.get("cursor"), identity), **caps, "account": identity["name"], "can_draft": self.drafts.available()}
        if not doc_comments.ID.fullmatch(cid):
            raise peer.Error("invalid_params", "请选择一条评论")
        if action == "comment":
            return {"comments": [docs.comment(token, cid, identity)], **caps}
        if action == "replies":
            return docs.replies(token, cid, req.get("cursor"), identity)
        if action == "context":
            if not identity["can_context"]:
                raise peer.Error("permission", "当前授权无法读取文档正文")
            thread = docs.comment(token, cid, identity)
            return {"comments": [thread], "context": docs.context(token, thread)}
        if action not in ("prepare_reply", "reply", "resolve", "reopen"):
            raise peer.Error("invalid_params", "文档评论操作无效")
        thread = docs.comment(token, cid, identity)
        if backend.personal_account() != account:
            raise peer.Error("account_mismatch", "飞书扫码账号已变更")
        if action in ("resolve", "reopen"):
            if not identity["can_resolve"]:
                raise peer.Error("permission", "当前授权无法修改评论状态")
            solved = action == "resolve"
            return {"solved": solved} if thread["solved"] == solved else docs.resolve(token, cid, solved, identity)

        if not identity["can_reply"] or thread["whole"] or thread["solved"]:
            raise peer.Error("permission", "当前评论暂无法回复，请在飞书查看")
        if action == "prepare_reply":
            return {"account": identity["name"]}
        text, ref = req.get("text") or "", req.get("ref") or ""
        if not text.strip() or len(text) > 4000 or not doc_comments.ID.fullmatch(ref):
            raise peer.Error("invalid_params", "回复或确认凭据无效")
        digest = hashlib.sha256(json.dumps([account, token, cid, text]).encode()).hexdigest()
        key = "reply:" + ref
        claimed, previous = self.claim(key, digest)
        if not claimed:
            if previous:
                return previous
            raise peer.Error("uncertain", "这条回复可能已经发出，请到飞书确认")
        result = {"reply": docs.reply(token, cid, text, identity)}
        try:
            self.finish(key, result)
        except OSError:
            log.warning("could not persist a confirmed document reply receipt")
        return result
