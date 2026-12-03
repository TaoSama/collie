"""Document protocol and OAuth contract tests with fictional inputs and no network."""
import copy
import json
import pathlib
import sys
import tempfile
import threading
import types
import unittest
from unittest.mock import patch

sys.path.insert(0, str(pathlib.Path(__file__).parents[1] / "pkg" / "adapter"))

import doc_comments
import doc_feed
import doc_inbox
import doc_web_payload
import lark
import main
import peer
from test_adapter import U

ACCOUNT = "feishu:1001"
MID = "7000000000000000012"
OTHER = "7000000000000000013"
FEED = "1002"
TOKEN = "example_doc"
SOURCE = {"account": ACCOUNT, "feed_id": FEED, "token": TOKEN, "type": 8}


class MockFeed:
    def __init__(self):
        self.unread = [MID, OTHER]
        self.calls = []
        self.uncertain = False
        self.client = types.SimpleNamespace(api=self.api, _gateway_post=self.gateway_post)
        self.U = U
        self.web_email = "member@example.test"
        self.gateway_failure = None
        self.doc_feed = doc_feed.DocFeed(self)

    def _personal_account(self, client):
        return self.personal_account() if client else ""

    def personal_account(self):
        return ACCOUNT

    def document_identity_email(self, client):
        return self.web_email if client is self.client else ""

    def gateway_post(self, packet):
        from google.protobuf.json_format import MessageToDict
        outer = packet
        methods = {1000: "feed.PullFeedCardsRequest", 14005: "docs.PullDocFeedsByIdsRequest"}
        method = methods[outer.cmd]
        _, request, response = U.gateway.resolve_cmd(method)
        params = MessageToDict(request.FromString(outer.payload), use_integers_for_enums=True)
        if self.gateway_failure == method:
            return U.P.Packet(status=429).SerializeToString()
        raw = self.api(method, params)
        return U.P.Packet(cmd=outer.cmd, payload=U.gateway.request_from_dict(response, raw).SerializeToString()).SerializeToString()

    def user_name(self, user, chat):
        return "示例作者"

    def api(self, method, params):
        self.calls.append((method, copy.deepcopy(params)))
        feed = {"id": FEED, "token": TOKEN, "type": 8, "title": "示例文档",
                "unreadMessageIds": list(self.unread), "lastMessageId": MID}
        msg = {"type": 2, "id": MID, "docFeedId": FEED, "content": "示例评论", "fromId": "1009", "isAtMe": True}
        if method == "feed.PullFeedCardsRequest":
            return {"docFeeds": {FEED: feed}, "docMessages": {MID: msg},
                    "nextCursor": 7000000000000000014 if not params.get("cursor") else 0, "userId": "1001"}
        if method == "docs.PullDocFeedsByIdsRequest":
            missed = {OTHER: {**msg, "id": OTHER, "type": 3}}
            return {"docFeeds": {FEED: feed}, "missedDocMessages": missed}
        if method == "docs.PutReadDocMessagesRequest":
            if self.uncertain:
                raise OSError("no receipt")
            self.unread.remove(params["messageIds"][0])
            return {}
        raise AssertionError(method)


class DocumentFeedTest(unittest.TestCase):
    def test_page_delivered_before_checkpoint_and_recovers_missing_ids(self):
        backend = MockFeed()
        events, checkpoints, state = [], [], {}

        def fail(event):
            events.append(event)
            return False

        def save(snapshot):
            checkpoints.append(copy.deepcopy(snapshot))

        backend.doc_feed.scan(fail, state, save, threading.Event())
        self.assertEqual(state, {})
        self.assertEqual(checkpoints, [])
        backend.doc_feed.scan(events.append, state, save, threading.Event())
        self.assertEqual({event["id"] for event in events}, {"doc:" + MID, "doc:" + OTHER})
        self.assertTrue(all(event["at_me"] for event in events))
        self.assertTrue(all(event["chat_id"] == doc_feed.document_chat(SOURCE) for event in events))
        pages = [params for method, params in backend.calls if method == "feed.PullFeedCardsRequest"]
        self.assertEqual({params["pullFeedType"] for params in pages}, {2, 3})
        self.assertEqual({params["businessType"] for params in pages}, {2})
        self.assertIn("7000000000000000014", [params.get("cursor") for params in pages])
        self.assertTrue(checkpoints[-1][ACCOUNT + ":done"]["complete"])

    def test_delivery_indexes_unread_once_per_feed_and_batch(self):
        backend = MockFeed()
        alternate, unused = "1003", "1004"
        alternate_mid = "7000000000000000014"
        feeds = {FEED: {"token": TOKEN, "type": 8, "unreadMessageIds": [MID]},
                 alternate: {"token": "alternate", "type": 8, "unreadMessageIds": [alternate_mid]},
                 unused: {"token": "unused", "type": 8}}
        messages = {
            OTHER: {"id": OTHER, "docFeedId": FEED, "type": 2, "createTime": 3},
            alternate_mid: {"id": alternate_mid, "docFeedId": alternate, "type": 2, "createTime": 2},
            MID: {"id": MID, "docFeedId": FEED, "type": 2, "createTime": 1},
            "7000000000000000015": {"docFeedId": unused, "type": 0},
        }

        def deliver():
            events = []
            self.assertEqual(backend.doc_feed.deliver(backend.client, ACCOUNT, feeds, messages, events.append), 3)
            return [(notice["feed_id"], notice["id"], notice["unread"])
                    for notice in (event["doc"]["notice"] for event in events)]

        with patch.object(doc_feed, "_unread", wraps=doc_feed._unread) as unread:
            self.assertEqual(deliver(), [(FEED, MID, True), (alternate, alternate_mid, True), (FEED, OTHER, False)])
            self.assertEqual(unread.call_count, 2)
            self.assertEqual([call.args[0] for call in unread.call_args_list], [feeds[FEED], feeds[alternate]])
            feeds[FEED]["unreadMessageIds"] = [OTHER]
            del feeds[alternate]["unreadMessageIds"]
            self.assertEqual(deliver(), [(FEED, MID, False), (alternate, alternate_mid, False), (FEED, OTHER, True)])
            self.assertEqual(unread.call_count, 4)

    def test_incomplete_push_hydrates_source_and_filters_known_ids(self):
        backend = MockFeed()
        request = U.L.docs.PushDocFeedRequest(status=1)
        request.docFeed.id = FEED
        request.docFeed.lastMessageId = OTHER
        request.docFeed.docMessageIds.append("not_decimal")
        request.docFeed.unreadMessageIds.append(int(MID))
        event = request.docMessages[MID]
        event.id, event.type, event.content = MID, 2, "示例正文"
        got = []
        backend.doc_feed.push(request.SerializeToString(), got.append)
        self.assertEqual({item["id"] for item in got}, {"doc:" + MID, "doc:" + OTHER})
        method, params = backend.calls[0]
        self.assertEqual(method, "docs.PullDocFeedsByIdsRequest")
        self.assertEqual(params["missedMessageIds"][FEED]["messageIds"], [MID, OTHER])
        backend.calls.clear()
        request.docFeed.type, request.docFeed.token = 8, TOKEN
        request.docFeed.ClearField("unreadMessageIds")
        backend.doc_feed.push(request.SerializeToString(), got.append)
        self.assertEqual(backend.calls, [])

    def test_retryable_gateway_failure_does_not_abort_other_stream_or_checkpoint_failed_page(self):
        backend = MockFeed()
        backend.gateway_failure = "docs.PullDocFeedsByIdsRequest"
        post = backend.client._gateway_post

        def recover_for_done(packet):
            outer = packet
            if outer.cmd == 1000 and U.L.feed.PullFeedCardsRequest.FromString(outer.payload).type == 2:
                backend.gateway_failure = None
            return post(packet)

        backend.client._gateway_post = recover_for_done
        state = {}
        backend.doc_feed.scan(lambda event: True, state, lambda snapshot: None, threading.Event())
        self.assertNotIn(ACCOUNT + ":inbox", state)
        self.assertTrue(state[ACCOUNT + ":done"]["complete"])
        backend.client._gateway_post = lambda packet: U.P.Packet(cmd=14005).SerializeToString()
        with self.assertRaises(peer.Error) as exc:
            backend.doc_feed.refresh(backend.client, FEED)
        self.assertEqual(exc.exception.code, "unavailable")

    def test_stale_cursor_restarts_once_without_committing_a_failed_page(self):
        backend = MockFeed()
        key = ACCOUNT + ":inbox"
        for fail_head in (False, True):
            with self.subTest(fail_head=fail_head):
                checkpoint = {"cursor": "7000000000000000020", "remaining": 3}
                state, saved, attempts, events = {key: checkpoint}, [], [], []

                def page(client, feed_type, cursor):
                    attempts.append(cursor)
                    if cursor or fail_head:
                        raise peer.Error("unavailable", "示例网关错误")
                    return {}, {}, "7000000000000000021"

                with patch.object(backend.doc_feed, "_page", side_effect=page), patch.object(
                        backend.doc_feed, "deliver", side_effect=lambda *args: events.append("delivered")):
                    with self.assertRaises(peer.Error):
                        backend.doc_feed._scan_stream(backend.client, ACCOUNT, "inbox", 1, None,
                                                       state, saved.append, threading.Event())
                if fail_head:
                    self.assertEqual(attempts, [checkpoint["cursor"], ""])
                    self.assertEqual(state[key], checkpoint)
                    self.assertEqual(saved, [])
                else:
                    self.assertEqual(attempts, [checkpoint["cursor"], "", "7000000000000000021"])
                    self.assertEqual(events, ["delivered"])
                    self.assertEqual(len(saved), 1)
                    self.assertEqual(state[key]["cursor"], "7000000000000000021")

    def test_one_read_attempt_only_for_selected_id(self):
        backend = MockFeed()
        claims = set()

        def claim(key):
            if key in claims:
                return False
            claims.add(key)
            return True

        result = backend.doc_feed.mark_read({"source": SOURCE, "notice": MID}, backend.client, claim)
        self.assertEqual(result["status"], "read")
        self.assertEqual(backend.unread, [OTHER])
        self.assertEqual([params for method, params in backend.calls if method == "docs.PutReadDocMessagesRequest"],
                         [{"messageIds": [MID], "token": TOKEN, "type": 8}])
        with self.assertRaises(peer.Error):
            backend.doc_feed.mark_read({"source": {**SOURCE, "token": "other"}, "notice": OTHER}, backend.client, claim)
        backend.uncertain = True
        for _ in range(2):
            with self.assertRaisesRegex(peer.Error, "暂未确认"):
                backend.doc_feed.mark_read({"source": SOURCE, "notice": OTHER}, backend.client, claim)
        self.assertEqual(sum(method == "docs.PutReadDocMessagesRequest" for method, _ in backend.calls), 2)
        self.assertEqual(backend.unread, [OTHER])


class MockDocs:
    def __init__(self):
        self.identity = {"name": "示例账号", "can_reply": True, "can_resolve": True, "can_context": True}
        self.calls = []
        self.uncertain = False

    def comment(self, token, cid, identity):
        return {"id": cid, "solved": False, "whole": False}

    def reply(self, token, cid, text, identity):
        self.calls.append((token, cid, text))
        if self.uncertain:
            raise peer.Error("uncertain", "未确认回复")
        return {"id": "example_reply", "text": text}


class DocumentActionTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.ext, self.backend, self.docs = main.Extension(), MockFeed(), MockDocs()
        self.ext.data = temp.name
        self.inbox = doc_inbox.DocumentInbox(self.ext, {})

    def test_replies_are_claimed_before_write_across_restart(self):
        request = {"action": "reply", "comment": "example_comment", "text": "示例回复", "ref": "example_ref"}

        def post(inbox, data=request):
            return inbox._comments(self.backend, ACCOUNT, self.docs, TOKEN, self.docs.identity, data)

        result = post(self.inbox)
        self.assertEqual(result, post(doc_inbox.DocumentInbox(self.ext, {})))
        self.assertEqual(self.docs.calls, [(TOKEN, "example_comment", "示例回复")])
        with self.assertRaisesRegex(peer.Error, "操作目标已变更"):
            post(self.inbox, {**request, "text": "变更正文"})
        self.docs.uncertain = True
        failed = {**request, "ref": "example_uncertain"}
        with self.assertRaisesRegex(peer.Error, "未确认"):
            post(self.inbox, failed)
        with self.assertRaisesRegex(peer.Error, "可能已经发出"):
            post(doc_inbox.DocumentInbox(self.ext, {}), failed)
        self.assertEqual(len(self.docs.calls), 2)

    def test_switch_and_default_read_setting_block_before_network(self):
        with self.assertRaisesRegex(peer.Error, "未开启"):
            self.inbox.action(self.backend, {"action": "read", "source": SOURCE, "notice": MID})
        with self.assertRaisesRegex(peer.Error, "账号已变更"):
            self.inbox.action(self.backend, {"action": "read", "source": {**SOURCE, "account": "feishu:1009"}, "notice": MID})
        self.assertFalse(self.backend.calls)

    def test_oauth_state_is_one_time_and_account_bound(self):
        configured = doc_inbox.DocumentInbox(self.ext, {"doc_app_id": "example_app", "doc_app_secret": "fake_app_secret"})
        oauth = configured.oauth
        redirect = "https://collie.example.test/api/inbox/lark-doc-auth"
        auth = oauth.authorize(ACCOUNT, SOURCE, redirect)
        from urllib.parse import parse_qs, urlsplit
        query = parse_qs(urlsplit(auth["url"]).query)
        self.assertEqual(query["redirect_uri"], [redirect])
        scopes = query["scope"][0].split()
        self.assertIn("contact:user.employee:readonly", scopes)
        self.assertNotIn("contact:user.enterprise_email:readonly", scopes)
        state = query["state"][0]
        profile = {"user_id": "example_employee", "open_id": "example_open", "enterprise_email": "MEMBER@example.test"}
        with patch.object(oauth, "_exchange", return_value={"access_token": "offline_fixture", "expires_in": 3600}), patch.object(
                doc_comments.OpenDocs, "profile", return_value=profile):
            self.assertEqual(oauth.finish(self.backend, state, "example_code")["chat"], doc_feed.document_chat(SOURCE))
            self.assertEqual(oauth.use(ACCOUNT)[:2], ("offline_fixture", "example_open"))
            self.assertEqual(oauth.use("feishu:1009")[0], "")
            with self.assertRaisesRegex(peer.Error, "过期"):
                oauth.finish(self.backend, state, "example_code")
            for wrong in ("other@example.test", ""):
                self.backend.web_email = wrong
                state = parse_qs(urlsplit(oauth.authorize(ACCOUNT, SOURCE, redirect)["url"]).query)["state"][0]
                with self.assertRaises(peer.Error):
                    oauth.finish(self.backend, state, "example_code")

            self.backend.web_email = "member@example.test"
            state = parse_qs(urlsplit(oauth.authorize(ACCOUNT, SOURCE, redirect)["url"]).query)["state"][0]
            def logout_during_exchange(**kwargs):
                self.assertTrue(oauth.mu.acquire(blocking=False))
                oauth.mu.release()
                oauth.clear()
                return {"access_token": "late_fixture", "expires_in": 3600}
            with patch.object(oauth, "_exchange", side_effect=logout_during_exchange), self.assertRaisesRegex(peer.Error, "已变更"):
                oauth.finish(self.backend, state, "example_code")
            self.assertEqual(oauth.use(ACCOUNT)[0], "")


class WebIdentityTest(unittest.TestCase):
    def test_enterprise_email_from_binary_chatter_response(self):
        uid = 7000000000000000020
        auth = types.SimpleNamespace(user_id=str(uid))
        client = types.SimpleNamespace(auth=auth)
        backend = lark.Feishu(U, "feishu", lambda credentials: None)
        backend.client, backend.self_chat = client, "1002"
        reply = U.L.chats.PullChatChattersByIDsResponse()
        reply.chatters[uid].id = str(uid)
        reply.chatters[uid].enterpriseEmail = "member@example.test"

        def post(packet):
            self.assertEqual(packet.cmd, 5023)
            request = U.L.chats.PullChatChattersByIDsRequest.FromString(packet.payload)
            self.assertEqual(list(request.chatterIds), [uid])
            return U.P.Packet(payload=reply.SerializeToString()).SerializeToString()

        client._gateway_post = post
        self.assertEqual(backend.document_identity_email(client), "member@example.test")
        reply.chatters[uid].id = "1009"
        self.assertEqual(backend.document_identity_email(client), "")


class WebDocsContractTest(unittest.TestCase):
    def test_wrapped_display_names_become_reply_authors(self):
        users = {
            "reader-alias": {"uid": "reader", "display_name": {"value": "示例作者"}, "name": "备用名字"},
            "plain": {"display_name": "纯文本名字"},
            "nested": {"display_name": {"value": {"value": "嵌套名字"}}},
            "fallback": {"display_name": {"value": {"unknown": "无效"}}, "name": "备用名字"},
            "unknown": {"display_name": {"value": 42}},
        }
        reply_rows = [
            {"reply_id": f"reply-{i}", "user_id": user, "create_timestamp": 1712345678000 + i * 1000,
             "content": "正文"}
            for i, user in enumerate(("reader", "plain", "nested", "fallback", "unknown"))
        ]
        reply_rows[0]["content"] = (
            '<at type="0" token="reader-alias">读者</at> '
            '<at type="22" href="https://example.test/docx/reference">示例链接</at>'
        )
        public = {"entities": {"users": users}, "comments": {"thread": {
            "comment_id": "thread", "quote": "示例引文", "position": '{"blockID":"example_block"}',
            "is_whole": 0, "finish": 1, "comment_list": reply_rows,
        }}}
        private = {"users": users, "comments": {"thread": {
            "comment_id": "thread", "comment_list": [{"reply_id": "reply-0", "user_id": "reader"}],
        }}}
        thread, = doc_web_payload.threads(public, private, TOKEN, {"ids": {"reader"}})
        self.assertEqual((thread["title"], thread["quote"], thread["block"]),
                         ("示例引文", "示例引文", "example_block"))
        self.assertIs(thread["whole"], False)
        self.assertIs(thread["solved"], True)
        self.assertEqual([reply["author"] for reply in thread["replies"]],
                         ["示例作者", "纯文本名字", "嵌套名字", "备用名字", "文档成员"])
        self.assertEqual(thread["replies"][0], {
            "id": "reply-0", "author": "示例作者", "text": "@读者 示例链接", "at": 1712345678,
            "parts": [{"text": "@读者"}, {"text": " "},
                      {"text": "示例链接", "url": "https://example.test/docx/reference"}],
            "at_me": True, "mine": True,
        })


class OpenDocsTest(unittest.TestCase):
    def test_comment_keeps_links_and_uses_the_outer_reply_cursor(self):
        link = "https://docs.example.test/wiki/reference?view=full"
        second_link = "http://example.test/docx/reference"
        identity = {"ids": {"reader"}, "name": "示例账号"}

        def reply(reply_id, at, elements):
            return {"reply_id": reply_id, "create_time": at, "content": {"elements": elements}}

        item = {"comment_id": "thread", "has_more": True, "page_token": "reply-page",
                "reply_list": {"replies": [
                    reply("second", 20, [{"type": "text_run", "text_run": {"text": "收到"}}]),
                    reply("root", 10, [
                        {"type": "text_run", "text_run": {"text": "参见\n"}},
                        {"type": "docs_link", "docs_link": {"url": link, "title": "参考文档"}},
                        {"type": "text_run", "text_run": {"text": " 或 "}},
                        {"type": "docs_link", "docs_link": {"url": second_link}},
                        {"type": "docs_link", "docs_link": {"url": "javascript:alert(1)", "text": "失效链接"}},
                        {"type": "person", "person": {"user_id": "reader", "name": "读者"}},
                    ]),
                ]}}
        thread = doc_comments._comment(item, TOKEN, identity)
        self.assertEqual(thread["next"], "reply-page")
        self.assertEqual([row["id"] for row in thread["replies"]], ["root", "second"])
        root = thread["replies"][0]
        self.assertTrue(root["at_me"])
        self.assertEqual(root["text"], f"参见\n参考文档 或 {second_link}失效链接@读者")
        self.assertEqual(root["parts"], [{"text": "参见\n"}, {"text": "参考文档", "url": link},
                                        {"text": " 或 "}, {"text": second_link, "url": second_link},
                                        {"text": "失效链接"}, {"text": "@读者"}])

    def test_document_links_reject_raw_whitespace_and_controls(self):
        for char in (" ", "\t", "\n", "\x00", "\x7f", "\x9f", "\u00a0", "\ufeff"):
            with self.subTest(char=repr(char)):
                self.assertEqual(doc_comments._web_url(f"https://example.test/raw{char}path"), "")
        encoded = "https://example.test/encoded%20space"
        self.assertEqual(doc_comments._web_url(encoded), encoded)

    def test_missing_user_token_reports_oauth_required_before_any_request(self):
        def unexpected_request(*args, **kwargs):
            self.fail("no request should be issued without a user token")

        docs = doc_comments.OpenDocs("feishu", "", unexpected_request)
        with self.assertRaises(peer.Error) as error:
            docs.identity("", set())
        self.assertEqual(error.exception.code, "oauth_required")

    def test_uses_user_scope_and_only_the_verified_anchor_and_neighbors(self):
        requests = []
        path = f"/open-apis/docx/v1/documents/{TOKEN}/blocks/"
        blocks = {
            "anchor": {"block_id": "anchor", "parent_id": "parent", "text": {"elements": [{"text_run": {"content": "原文"}}, {"mention_user": {"user_id": "example_open"}}]}},
            "sibling": {"block_id": "sibling", "parent_id": "parent", "text": {"elements": [{"text_run": {"content": "相邻段落"}}]}},
            "parent": {"block_id": "parent", "children": ["before", "anchor", "sibling", "skip"]},
        }

        def request(method, url, **kw):
            self.assertEqual(kw["headers"], {"Authorization": "Bearer offline_fixture"})
            self.assertFalse(kw["allow_redirects"])
            requests.append((method, url))
            tail = url.split("/open-apis")[1]
            data = {}
            if tail == "/authen/v1/user_info":
                data = {"user_id": "example_employee", "name": "示例账号", "open_id": "example_open"}
            elif tail.endswith("/batch_query"):
                data = {"items": [{"comment_id": "example_comment", "quote": "引用原文", "relation": {
                    "relation": json.dumps({"positionInfo": {"blockID": "anchor", "documentID": TOKEN}})}}]}
            elif path in url:
                data = {"block": blocks.get(url.rsplit("/", 1)[1], {})}
            return types.SimpleNamespace(status_code=200, json=lambda: {"code": 0, "data": data})

        docs = doc_comments.OpenDocs("feishu", "offline_fixture", request)
        identity = docs.identity("example_open", {doc_comments.SCOPE_DOCX})
        with self.assertRaisesRegex(peer.Error, "不一致"):
            docs.identity("other_open", set())
        self.assertTrue(identity["can_context"])
        self.assertFalse(identity["can_reply"])
        thread = docs.comment(TOKEN, "example_comment", identity)
        self.assertEqual(thread["quote"], "引用原文")
        self.assertEqual(docs.context(TOKEN, thread), ["原文@成员", "相邻段落"])
        self.assertFalse(any(url.endswith("/skip") for _, url in requests))
