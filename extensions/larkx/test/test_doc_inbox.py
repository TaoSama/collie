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
import main
import peer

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
        self.client = types.SimpleNamespace(api=self.api)
        self.U = types.SimpleNamespace(L=None)
        self.doc_feed = doc_feed.DocFeed(self)

    def _personal_account(self, client):
        return self.personal_account() if client else ""

    def personal_account(self):
        return ACCOUNT

    def user_name(self, user, chat):
        return "示例作者"

    def api(self, method, params):
        self.calls.append((method, copy.deepcopy(params)))
        feed = {"id": FEED, "token": TOKEN, "type": 8, "title": "示例文档",
                "unreadMessageIds": list(self.unread), "lastMessageId": MID}
        msg = {"type": 2, "id": MID, "docFeedId": FEED, "content": "示例评论", "fromId": "1009", "isAtMe": True}
        if method == "feed.PullFeedCardsRequest":
            return {"docFeeds": {FEED: feed}, "docMessages": {MID: msg},
                    "nextCursor": 7000000000000000014 if not params.get("cursor") else 0}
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
        state = query["state"][0]
        with patch.object(oauth, "_exchange", return_value={"access_token": "offline_fixture", "expires_in": 3600}), patch.object(
                doc_comments.OpenDocs, "identity", return_value=self.docs.identity):
            self.assertEqual(oauth.finish(self.backend, state, "example_code")["chat"], doc_feed.document_chat(SOURCE))
            self.assertEqual(oauth.use(ACCOUNT)[0], "offline_fixture")
            self.assertEqual(oauth.use("feishu:1009")[0], "")
            with self.assertRaisesRegex(peer.Error, "过期"):
                oauth.finish(self.backend, state, "example_code")


class OpenDocsTest(unittest.TestCase):
    def test_uses_user_scope_and_only_the_verified_anchor_and_neighbors(self):
        requests = []
        path = f"/open-apis/docx/v1/documents/{TOKEN}/blocks/"
        blocks = {
            "anchor": {"block_id": "anchor", "parent_id": "parent", "text": {"elements": [{"type": "text_run", "text_run": {"text": "原文"}}]}},
            "sibling": {"block_id": "sibling", "parent_id": "parent", "text": {"elements": [{"type": "text_run", "text_run": {"text": "相邻段落"}}]}},
            "parent": {"block_id": "parent", "children": ["before", "anchor", "sibling", "skip"]},
        }

        def request(method, url, **kw):
            self.assertEqual(kw["headers"], {"Authorization": "Bearer offline_fixture"})
            self.assertFalse(kw["allow_redirects"])
            requests.append((method, url))
            tail = url.split("/open-apis")[1]
            data = {}
            if tail == "/authen/v1/user_info":
                data = {"user_id": "1001", "name": "示例账号", "open_id": "example_open"}
            elif tail.endswith("/batch_query"):
                data = {"items": [{"comment_id": "example_comment", "quote": "引用原文", "relation": {
                    "relation": json.dumps({"positionInfo": {"blockID": "anchor", "documentID": TOKEN}})}}]}
            elif path in url:
                data = {"block": blocks.get(url.rsplit("/", 1)[1], {})}
            return types.SimpleNamespace(status_code=200, json=lambda: {"code": 0, "data": data})

        docs = doc_comments.OpenDocs("feishu", "offline_fixture", request)
        identity = docs.identity(ACCOUNT, {doc_comments.SCOPE_DOCX})
        with self.assertRaisesRegex(peer.Error, "不一致"):
            docs.identity("feishu:1009", set())
        self.assertTrue(identity["can_context"])
        self.assertFalse(identity["can_reply"])
        thread = docs.comment(TOKEN, "example_comment", identity)
        self.assertEqual(thread["quote"], "引用原文")
        self.assertEqual(docs.context(TOKEN, thread), ["原文", "相邻段落"])
        self.assertFalse(any(url.endswith("/skip") for _, url in requests))
