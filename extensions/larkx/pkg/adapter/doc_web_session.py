"""Bound authenticated document requests to the account's web region."""
import re
import time
from urllib.parse import urlencode, urljoin, urlsplit, urlunsplit

from doc_comments import _web_url
import peer

SITE_DOMAINS = {"feishu.cn": ("feishu.cn", "larkoffice.com"), "larksuite.com": ("larksuite.com",)}
DOMAINS = tuple(domain for region in SITE_DOMAINS.values() for domain in region)
HOST = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*")
CSRF = "csrf_token"
RETRY_DELAYS = (0.25, 0.5)


def domain_matches(host, domains):
    return any(host == domain or host.endswith("." + domain) for domain in domains)


def document_url(value):
    if not _web_url(value) or "\\" in value:
        return None
    url = urlsplit(value)
    if url.scheme != "https" or url.netloc.lower() != url.hostname or not HOST.fullmatch(url.hostname):
        return None
    return url if domain_matches(url.hostname, DOMAINS) else None


class WebSession:
    def __init__(self, auth, source, request=None, sleep=time.sleep, user_agent=""):
        import requests

        self.source = source
        self.user_agent = user_agent
        self.request = requests.request if request is None else request
        self.sleep = sleep
        self.domains = SITE_DOMAINS.get(getattr(getattr(auth, "region", None), "domain", ""), ())
        self.cookies = getattr(auth, "cookies", {}) or {}
        self.csrf = requests.cookies.RequestsCookieJar()
        if isinstance(self.cookies, dict) and domain_matches(source.hostname, self.domains):
            # Older sign-ins retain a flat cookie map. Scope document CSRF to the original host.
            if self.cookies.get(CSRF):
                cookie = requests.cookies.create_cookie(CSRF, self.cookies[CSRF], domain=source.hostname,
                                                        path="/", secure=True)
                cookie.domain_specified = False
                self.csrf.set_cookie(cookie)

    def _cookies_for(self, url):
        import requests

        if not domain_matches(url.hostname, self.domains):
            raise peer.Error("web_unavailable", "当前扫码会话无法访问这个文档站点")
        if isinstance(self.cookies, dict):
            # Only the web session is needed from the legacy map.
            values = {key: self.cookies[key] for key in ("session",) if self.cookies.get(key)}
        else:
            values = self._matching(self.cookies, url)
        values.update(self._matching(self.csrf, url))
        if not values:
            raise peer.Error("web_unavailable", "当前扫码会话没有这个文档站点的登录信息")
        return values

    @staticmethod
    def _matching(jar, url):
        from requests import Request
        from requests.cookies import get_cookie_header
        from http.cookies import SimpleCookie

        # CookieJar's liberal policy also matches subdomains for host-only cookies.
        scoped = jar.copy()
        for cookie in list(scoped):
            domain = cookie.domain.lstrip(".").lower()
            if not domain or (not cookie.domain_specified and domain != url.hostname):
                scoped.clear(cookie.domain, cookie.path, cookie.name)
        header = get_cookie_header(scoped, Request("GET", url.geturl()).prepare()) or ""
        parsed = SimpleCookie(header)
        return {name: value.value for name, value in parsed.items()}

    def can_write(self, path):
        url = self.source._replace(path="/space/api/" + path, query="", fragment="")
        return bool(self._cookies_for(url).get(CSRF))

    def _send(self, url, form, writing):
        cookies = self._cookies_for(url)
        origin = "https://" + url.hostname
        referer = urlunsplit(("https", url.hostname, self.source.path, "", ""))
        headers = {"Referer": referer}
        if self.user_agent:
            headers["User-Agent"] = self.user_agent
        if form is not None:
            headers.update({"Origin": origin, "Content-Type": "application/x-www-form-urlencoded"})
            if cookies.get(CSRF):
                headers["x-csrftoken"] = cookies[CSRF]
            elif writing:
                raise peer.Error("web_unavailable", "当前扫码会话暂时无法写入文档评论")
        try:
            response = self.request("POST" if form is not None else "GET", url.geturl(), headers=headers,
                                    cookies=cookies, data=form, allow_redirects=False, timeout=(3, 4))
        except OSError as exc:
            raise self._failure(writing) from exc
        for cookie in getattr(response, "cookies", ()):
            if cookie.name == CSRF and domain_matches(url.hostname, (cookie.domain.lstrip("."),)):
                self.csrf.set_cookie(cookie)
        return response

    @staticmethod
    def _failure(writing):
        return peer.Error("uncertain" if writing else "web_unavailable",
                          "暂未确认写入结果，请到飞书查看" if writing else "暂时无法读取飞书文档评论")

    def api(self, path, *, params=None, form=None, writing=False):
        url = self.source._replace(path="/space/api/" + path, query=urlencode(params or {}), fragment="")
        redirected = False
        delays = iter(RETRY_DELAYS)
        while True:
            response = self._send(url, form, writing)
            status = response.status_code
            if status == 302 and not redirected:
                target = document_url(urljoin(url.geturl(), response.headers.get("Location", "")))
                if (target is not None and target.hostname != url.hostname and target.path == url.path
                        and target.query == url.query and not target.fragment):
                    url, redirected = target, True
                    continue
            if status == 429:
                delay = next(delays, None)
                if delay is not None:
                    self.sleep(delay)
                    continue
                raise peer.Error("rate_limited", "文档评论请求过于频繁，请稍后重试")
            break
        if status in (401, 403) or 300 <= status < 400:
            raise peer.Error("permission", "当前账号无法访问这个文档或评论")
        if status == 404:
            raise peer.Error("missing", "文档或评论已不可用")
        if status >= 500:
            raise self._failure(writing)
        try:
            result = response.json()
        except ValueError as exc:
            raise self._failure(writing) from exc
        if not isinstance(result, dict):
            raise self._failure(writing)
        code = result.get("code")
        if status != 200 or code not in (None, 0, "0"):
            raise peer.Error("web_unavailable" if not writing else "rejected", "飞书未能完成此文档操作")
        if code is None and (writing or "data" not in result):
            raise self._failure(writing)
        return result.get("data")
