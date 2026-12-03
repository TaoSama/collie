"""The browser grants document OAuth; user tokens stay on the connector computer."""
import logging
import secrets
import threading
import time
from urllib.parse import urlencode

import doc_comments
import peer

log = logging.getLogger("larkx")
FILE = "doc-oauth.json"
STATE_TTL = 600
SCOPE = " ".join(("offline_access", "docs:document.comment:read", doc_comments.SCOPE_CREATE,
                  doc_comments.SCOPE_UPDATE, doc_comments.SCOPE_DOCX, "contact:user.employee:readonly"))


class DocOAuth:
    def __init__(self, inbox, app_id, app_secret):
        self.inbox = inbox
        self.region = inbox.ext.region
        self.app_id, self.app_secret = app_id, app_secret
        self.mu = threading.Lock()
        self.states = {}
        self.binding_generation = 0

    @property
    def configured(self):
        return bool(self.app_id and self.app_secret)

    def authorize(self, account, source, redirect):
        if not self.configured:
            raise peer.Error("oauth_required", "请先在接入中配置飞书文档授权应用")
        state = secrets.token_urlsafe(32)
        now = time.monotonic()
        with self.mu:
            self.states = {key: value for key, value in self.states.items() if now - value["at"] < STATE_TTL}
            self.states[state] = {"at": now, "account": account, "source": source, "redirect": redirect}
        domain = "larksuite.com" if self.region == "lark" else "feishu.cn"
        query = urlencode({"client_id": self.app_id, "redirect_uri": redirect, "response_type": "code",
                           "scope": SCOPE, "state": state})
        return {"url": "https://accounts." + domain + "/open-apis/authen/v1/authorize?" + query}

    def _exchange(self, **grant):
        import requests

        host = doc_comments.OpenDocs(self.region, "").host
        try:
            response = requests.post(host + "/open-apis/authen/v2/oauth/token",
                                     json={"client_id": self.app_id, "client_secret": self.app_secret, **grant},
                                     timeout=(4, 7), allow_redirects=False)
            data = response.json()
            if not isinstance(data, dict):
                raise ValueError("expected an object")
        except (OSError, ValueError) as exc:
            raise peer.Error("unavailable", "暂时无法连接飞书用户授权") from exc
        if response.status_code != 200 or data.get("code") != 0 or not data.get("access_token"):
            raise peer.Error("oauth_required", "飞书用户授权已失效，请重新授权")
        return data

    def finish(self, backend, state, code):
        if not self.configured:
            raise peer.Error("oauth_required", "飞书文档授权应用未配置")
        with self.mu:
            entry = self.states.pop(state, None)
            generation = self.binding_generation
        account = backend.personal_account()
        client = backend.client
        if not entry or time.monotonic() - entry["at"] >= STATE_TTL or entry["account"] != account:
            raise peer.Error("account_mismatch", "授权已过期或扫码账号已切换")
        if not code:
            raise peer.Error("oauth_required", "未完成飞书用户授权")
        data = self._exchange(grant_type="authorization_code", code=code, redirect_uri=entry["redirect"])
        profile = doc_comments.OpenDocs(self.region, data["access_token"]).profile()
        subject = profile.get("open_id") or ""
        enterprise = (profile.get("enterprise_email") or "").strip().casefold()
        try:
            web_enterprise = backend.document_identity_email(client).strip().casefold()
        except (OSError, ValueError) as exc:
            raise peer.Error("unavailable", "暂时无法读取扫码账号的身份") from exc
        if not subject or not enterprise or not web_enterprise:
            raise peer.Error("identity_unavailable", "无法读取两个账号的企业邮箱，无法绑定文档授权")
        if enterprise != web_enterprise:
            raise peer.Error("account_mismatch", "文档授权与扫码账号的企业邮箱不一致")
        with self.mu:
            if generation != self.binding_generation or client is not backend.client or backend.personal_account() != account:
                raise peer.Error("account_mismatch", "飞书扫码账号已变更，请重新授权")
            self._save(account, data, subject)
            self.binding_generation += 1
        from doc_feed import document_chat
        return {"chat": document_chat(entry["source"])}

    def _save(self, account, data, subject, old=None):
        old = old or {}
        record = {"account": account, "app_id": self.app_id, "subject": subject, "access_token": data["access_token"],
                  "refresh_token": data.get("refresh_token") or old.get("refresh_token", ""),
                  "scope": data.get("scope") or old.get("scope", ""),
                  "expires": time.time() + int(data.get("expires_in") or 0)}
        self.inbox._write(FILE, record)
        return record

    def bound_scopes(self, account):
        with self.mu:
            saved = self.inbox._read(FILE)
        if (saved.get("account") != account or saved.get("app_id") != self.app_id or not saved.get("subject") or not saved.get("access_token")
                or (saved.get("expires", 0) <= time.time() + 20 and not saved.get("refresh_token"))):
            return set()
        return set((saved.get("scope") or "").split())

    def use(self, account):
        with self.mu:
            saved = self.inbox._read(FILE)
            subject = saved.get("subject")
            if saved.get("account") != account or saved.get("app_id") != self.app_id or not subject:
                return "", "", set()
            if saved.get("expires", 0) <= time.time() + 20:
                if not self.configured or not saved.get("refresh_token"):
                    return "", "", set()
                data = self._exchange(grant_type="refresh_token", refresh_token=saved["refresh_token"])
                saved = self._save(account, data, subject, saved)
        return saved.get("access_token") or "", subject, set((saved.get("scope") or "").split())

    def clear(self):
        self.inbox.clear_web_session()
        with self.mu:
            self.binding_generation += 1
            self.states.clear()
            self.inbox._write(FILE, {})
