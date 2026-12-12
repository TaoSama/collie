import base64
import tempfile
import unittest
import zlib
from types import SimpleNamespace
from unittest.mock import patch

import requests

from test_adapter import FakeClient, U, answer, lark
import lark_files
import lark_inbox
from main import Extension
from peer import Error

PAN = U.L.pan
FILE_KEY = "file_v3_test_key_0001"


def blob(name="probe.zip", content=b"PK\x03\x04probe", mime="application/zip"):
    return {"data": base64.b64encode(content).decode(), "name": name, "mime": mime}


def backend(receipt=None):
    feishu = lark.Feishu(U, "feishu", lambda _: None)
    feishu.client = FakeClient(receipt if receipt is not None else answer("123"))
    feishu.client.auth = SimpleNamespace(region=U.region.get_region("feishu"), csrf_token="",
                                         cookies={"session": "test"})
    return feishu


def extension(tmp_path, f):
    ext = Extension()
    ext.data, ext.account, ext.lark, ext.backend = tmp_path, "example", lark, f
    ext.sent = ext._read_sent()
    return ext


class UploadResponses:
    """Answers the three upload endpoints with real protobuf frames."""

    def __init__(self, content, complete_code=0):
        self.content = content
        self.complete_code = complete_code
        self.wrong_crc = False
        self.calls = []

    def __call__(self, url, **kwargs):
        self.calls.append((url, kwargs))
        if url.endswith("/upload/create"):
            body = PAN.CreateFileUploadResponse(uploadId=FILE_KEY).SerializeToString()
        elif url.endswith("/upload/part"):
            part_id = kwargs["params"]["part_id"]
            crc = zlib.crc32(kwargs["data"])
            if self.wrong_crc:
                crc += 1
            body = PAN.UploadFilePartResponse(partId=part_id, crc32=crc).SerializeToString()
        elif url.endswith("/upload/complete"):
            body = PAN.CompleteFileUploadResponse(code=self.complete_code).SerializeToString()
        else:
            raise AssertionError("unexpected upload url %s" % url)
        return SimpleNamespace(status_code=200, content=body)


class MalformedUploadResponses(UploadResponses):
    def __init__(self, content, endpoint):
        super().__init__(content)
        self.endpoint = endpoint

    def __call__(self, url, **kwargs):
        response = super().__call__(url, **kwargs)
        if url.endswith(self.endpoint):
            response.content = b"\x80"  # truncated protobuf varint
        return response


class DecodeFiles(unittest.TestCase):
    def test_decodes_name_mime_and_size(self):
        f, = lark_files.decode_files([blob()])
        self.assertEqual((f.name, f.mime, f.size), ("probe.zip", "application/zip", len(b"PK\x03\x04probe")))

    def test_rejects_bad_payloads(self):
        for bad, error in [
            (None, "文件内容无法读取"),
            ([{}], "文件内容无法读取"),
            ([{"data": "!!!", "name": "x.zip"}], "文件内容无法读取"),
            ([{"data": base64.b64encode(b"").decode(), "name": "empty.zip"}], "不能发送空文件"),
            ([{"data": base64.b64encode(b"x").decode()}], "文件名缺失"),
        ]:
            with self.subTest(error=error):
                with self.assertRaisesRegex(lark.NotSent, error):
                    lark_files.decode_files(bad)

    def test_rejects_files_over_the_limit(self):
        too_big = {"data": "A" * (4 * ((lark_files.FILE_MOST + 2) // 3) + 4), "name": "big.zip"}
        with self.assertRaisesRegex(lark.NotSent, "100 MiB"):
            lark_files.decode_files([too_big])


class FileUpload(unittest.TestCase):
    def test_create_part_complete_returns_the_message_meta(self):
        f = backend()
        files = lark_files.decode_files([blob()])
        replies = UploadResponses(files[0].content)
        with patch.object(lark_files.requests, "post", side_effect=replies) as post:
            meta, = lark_files.upload_files(f.client.auth, PAN, files)
        self.assertEqual(meta, {"key": FILE_KEY, "name": "probe.zip",
                                "size": files[0].size, "mime": "application/zip"})
        urls = [url.removeprefix(f.client.auth.region.file_host) for url, _ in replies.calls]
        self.assertEqual(urls, ["/upload/create", "/upload/part", "/upload/complete"])
        self.assertEqual(post.call_args.kwargs["headers"]["Content-Type"], "application/x-protobuf")
        part_call = replies.calls[1][1]
        self.assertEqual(part_call["params"], {"upload_id": FILE_KEY, "part_id": 1})
        self.assertEqual(part_call["data"], files[0].content)

    def test_chunked_upload_numbers_every_part(self):
        f = backend()
        content = b"0123456789abcdef" * 8
        files = lark_files.decode_files([blob("chunked.bin", content)])
        replies = UploadResponses(content)
        with patch.object(lark_files, "PART_SIZE", 32), \
                patch.object(lark_files.requests, "post", side_effect=replies):
            lark_files.upload_files(f.client.auth, PAN, files)
        part_calls = [kw for url, kw in replies.calls if url.endswith("/upload/part")]
        self.assertEqual([kw["params"]["part_id"] for kw in part_calls], [1, 2, 3, 4])
        self.assertEqual(b"".join(kw["data"] for kw in part_calls), content)

    def test_upload_failures_raise_not_sent(self):
        f = backend()
        files = lark_files.decode_files([blob()])
        with patch.object(lark_files.requests, "post",
                          return_value=SimpleNamespace(status_code=403, content=b"")):
            with self.assertRaisesRegex(lark.NotSent, "HTTP 403"):
                lark_files.upload_files(f.client.auth, PAN, files)
        bad_crc = UploadResponses(files[0].content)
        bad_crc.wrong_crc = True
        with patch.object(lark_files.requests, "post", side_effect=bad_crc):
            with self.assertRaisesRegex(lark.NotSent, "校验失败"):
                lark_files.upload_files(f.client.auth, PAN, files)
        rejected = UploadResponses(files[0].content, complete_code=3)
        with patch.object(lark_files.requests, "post", side_effect=rejected):
            with self.assertRaisesRegex(lark.NotSent, "没有确认文件上传"):
                lark_files.upload_files(f.client.auth, PAN, files)


class FilePost(unittest.TestCase):
    def _send(self, f, files, text="", **kwargs):
        replies = UploadResponses(files[0].content)
        with patch.object(lark_files.requests, "post", side_effect=replies):
            mid = f.post("41", text, files=files, **kwargs)
        return mid

    def test_file_only_sends_a_type_3_message(self):
        f = backend()
        files = lark_files.decode_files([blob()])
        self.assertEqual(self._send(f, files), "123")
        packet, = f.client.sent
        req = U.L.messages.PutMessageRequest.FromString(packet.payload)
        self.assertEqual((packet.cmd, req.type, req.chatId), (5, 3, "41"))  # type 3 = FILE
        self.assertEqual((req.content.fileKey, req.content.fileName, req.content.fileMime),
                         (FILE_KEY, "probe.zip", "application/zip"))
        self.assertEqual(req.content.fileSize, files[0].size)
        self.assertIn(req.cid, f.own_cids)

    def test_files_go_before_the_rich_post(self):
        f = backend()
        files = lark_files.decode_files([blob("a.zip"), blob("b.bin", b"raw", mime="application/octet-stream")])
        self._send(f, files, text="说明")
        self.assertEqual(len(f.client.sent), 3)
        types = [U.L.messages.PutMessageRequest.FromString(p.payload).type for p in f.client.sent]
        self.assertEqual(types, [3, 3, 2])

class RollbackClient(FakeClient):
    """First file put is accepted (m1); the second fails. Rollback then talks
    real gateway frames: cmd 9 deletes, cmd 8 reads the message back."""

    def __init__(self, put_error, *, delete_status=0, delete_error=None, readback_deleted=True):
        super().__init__(answer("m1"))
        self.put_error = put_error
        self.delete_status = delete_status
        self.delete_error = delete_error
        self.readback_deleted = readback_deleted
        self.recalled = []
        self.pull_count = 0

    def _gateway_post(self, packet):
        if packet.cmd == 5:
            req = U.L.messages.PutMessageRequest.FromString(packet.payload)
            if req.type == 3 and len(self.sent) == 1:
                raise self.put_error
            return super()._gateway_post(packet)
        if packet.cmd == 9:
            req = U.L.messages.DeleteMessageRequest.FromString(packet.payload)
            self.recalled.append(req.id)
            if self.delete_error is not None:
                raise self.delete_error
            # HTTP 200 frame; the business answer lives in Packet.status.
            return U.P.Packet(cmd=9, status=self.delete_status).SerializeToString()
        if packet.cmd == 8:
            self.pull_count += 1
            status = U.L.entities.Message.DELETED if self.readback_deleted else U.L.entities.Message.NORMAL
            _, _, response = U.gateway.resolve_cmd("messages.PullMessagesByIdsRequest")
            payload = U.gateway.request_from_dict(response, {
                "messages": {"m1": {"id": "m1", "chatId": "41", "type": 3, "status": status}},
            }).SerializeToString()
            return U.P.Packet(cmd=8, payload=payload).SerializeToString()
        raise AssertionError("unexpected gateway cmd %s" % packet.cmd)


def rollback_backend(client):
    f = lark.Feishu(U, "feishu", lambda _: None)
    f.client = client
    f.client.auth = SimpleNamespace(region=U.region.get_region("feishu"), cookies={"session": "t"})
    return f


def two_files():
    return lark_files.decode_files([blob("a.zip"), blob("b.bin", b"raw")])


class FilePost(unittest.TestCase):
    def _send(self, f, files, text="", **kwargs):
        replies = UploadResponses(files[0].content)
        with patch.object(lark_files.requests, "post", side_effect=replies):
            mid = f.post("41", text, files=files, **kwargs)
        return mid

    def test_file_only_sends_a_type_3_message(self):
        f = backend()
        files = lark_files.decode_files([blob()])
        self.assertEqual(self._send(f, files), "123")
        packet, = f.client.sent
        req = U.L.messages.PutMessageRequest.FromString(packet.payload)
        self.assertEqual((packet.cmd, req.type, req.chatId), (5, 3, "41"))  # type 3 = FILE
        self.assertEqual((req.content.fileKey, req.content.fileName, req.content.fileMime),
                         (FILE_KEY, "probe.zip", "application/zip"))
        self.assertEqual(req.content.fileSize, files[0].size)
        self.assertIn(req.cid, f.own_cids)

    def test_files_go_before_the_rich_post(self):
        f = backend()
        files = lark_files.decode_files([blob("a.zip"), blob("b.bin", b"raw", mime="application/octet-stream")])
        self._send(f, files, text="说明")
        self.assertEqual(len(f.client.sent), 3)
        types = [U.L.messages.PutMessageRequest.FromString(p.payload).type for p in f.client.sent]
        self.assertEqual(types, [3, 3, 2])

    def test_failed_put_recalls_the_file_messages_already_sent(self):
        client = RollbackClient(requests.HTTPError("400", response=SimpleNamespace(status_code=400)))
        f = rollback_backend(client)
        with patch.object(lark_files.requests, "post", side_effect=UploadResponses(b"raw")):
            with self.assertRaises(lark.NotSent):
                f.post("41", "", files=two_files())
        # A status-checked delete followed by a readback that sees the message gone.
        self.assertEqual(client.recalled, ["m1"])
        self.assertGreaterEqual(client.pull_count, 1)

    def test_unsure_outcome_also_recalls_confirmed_messages(self):
        client = RollbackClient(requests.ReadTimeout("no answer"))
        f = rollback_backend(client)
        with patch.object(lark_files.requests, "post", side_effect=UploadResponses(b"raw")):
            with self.assertRaises(lark.Unsure):
                f.post("41", "", files=two_files())
        self.assertEqual(client.recalled, ["m1"])
        self.assertGreaterEqual(client.pull_count, 1)

    def test_recall_business_status_403_settles_as_unsure(self):
        # HTTP 200 carrying Packet.status=403 is a gateway refusal: without the
        # business-status check the recall would look successful.
        client = RollbackClient(requests.HTTPError("400", response=SimpleNamespace(status_code=400)),
                                delete_status=403)
        f = rollback_backend(client)
        with patch.object(lark_files.requests, "post", side_effect=UploadResponses(b"raw")):
            with self.assertRaisesRegex(lark.Unsure, "撤回失败"):
                f.post("41", "", files=two_files())
        self.assertEqual(client.recalled, ["m1"])  # the delete was attempted and refused
        self.assertEqual(client.pull_count, 0)     # nothing to read back after the refusal

    def test_recall_not_confirmed_by_readback_settles_as_unsure(self):
        # The delete answers success, but every readback still shows NORMAL:
        # the recall is unconfirmed, so the ref must stay uncertain.
        client = RollbackClient(requests.HTTPError("400", response=SimpleNamespace(status_code=400)),
                                readback_deleted=False)
        f = rollback_backend(client)
        with patch.object(lark_files.requests, "post", side_effect=UploadResponses(b"raw")):
            with self.assertRaisesRegex(lark.Unsure, "撤回失败"):
                f.post("41", "", files=two_files())
        self.assertEqual(client.recalled, ["m1"])
        self.assertEqual(client.pull_count, len(lark_inbox.RECALL_READBACK_WAITS))

    def test_publish_opens_one_topic_for_every_file(self):
        f = backend()
        f.client.thread = True
        f.chats_now = lambda ids: {ids[0]: {"chatMode": lark.CHAT_TOPICS}}
        files = lark_files.decode_files([blob("a.zip"), blob("b.bin", b"raw")])
        self._send(f, files, reply_mode="publish")
        reqs = [U.L.messages.PutMessageRequest.FromString(p.payload) for p in f.client.sent]
        self.assertEqual([r.type for r in reqs], [3, 3])
        first, second = reqs
        self.assertTrue(first.isThreadGroupTopic)
        self.assertFalse(first.rootId)
        # The sibling comments into the topic opened by the first message.
        self.assertEqual((second.rootId, second.parentId), ("123", "123"))
        self.assertFalse(second.isThreadGroupTopic)

    def test_download_link_reaches_the_rich_post(self):
        f = backend()
        files = lark_files.decode_files([blob()])
        link = "https://hub.example/dl/o123/0?exp=1&sig=abc"
        with patch.object(lark_files.requests, "post", side_effect=UploadResponses(files[0].content)):
            f.post("41", "结果", files=files, link=link)
        post_req = U.L.messages.PutMessageRequest.FromString(f.client.sent[-1].payload)
        self.assertEqual(post_req.type, 2)
        self.assertIn(link, post_req.content.richText.innerText)

    def test_link_only_still_sends_a_post(self):
        f = backend()
        link = "https://hub.example/dl/o123/0?exp=1&sig=abc"
        mid = f.post("41", "", link=link)
        self.assertEqual(mid, "123")
        req = U.L.messages.PutMessageRequest.FromString(f.client.sent[0].payload)
        self.assertEqual((req.type, 2), (req.type, 2))
        self.assertIn(link, req.content.richText.innerText)


class FileDelivery(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.data = directory.name

    def test_send_files_claims_the_ref_and_returns_the_message_id(self):
        f = backend()
        ext = extension(self.data, f)
        files = lark_files.decode_files([blob()])
        replies = UploadResponses(files[0].content)
        with patch.object(lark_files.requests, "post", side_effect=replies):
            self.assertEqual(ext.send({"ref": "out", "chat": "41", "files": [blob()]}),
                             {"message_id": "123"})
        self.assertEqual(ext._read_sent()["out"]["id"], "123")

    def test_bound_bot_dm_rejects_files(self):
        f = backend()
        ext = extension(self.data, f)
        with patch.object(lark_files.requests, "post") as post:
            with self.assertRaisesRegex(Error, "以本人身份只支持直接发送文字"):
                ext.send({"ref": "bot", "chat": "41", "files": [blob()],
                          "expected_account": "feishu:example"})
        post.assert_not_called()
        self.assertFalse(f.client.sent)

    def test_overflow_link_before_footer_renders_the_footer_once(self):
        # R3: the hub puts the download block ahead of the trailing footer, so
        # the adapter's suffix strip keeps working and the rich post carries
        # one footer instead of a body copy plus the footer quote.
        footer = "🤖 AI 代答，仅供参考 · TestAgent · TestModel · 1秒"
        block = "文件太大，发下载链接（24 小时内有效）：\nsecond.bin：https://hub.example/dl/o1/1?exp=1&sig=a"
        wire_text = "正文\n\n" + block + "\n\n" + footer
        f = backend()
        ext = extension(self.data, f)
        ext.send({"ref": "out-answer-overflow", "chat": "41", "text": wire_text, "footer": footer})
        req = U.L.messages.PutMessageRequest.FromString(f.client.sent[0].payload)
        inner = req.content.richText.innerText
        self.assertEqual(inner.count(footer), 1, inner)
        self.assertIn(block, inner)
        self.assertTrue(inner.rstrip().endswith(footer), inner)

    def test_result_link_is_forwarded_to_the_backend(self):
        f = backend()
        ext = extension(self.data, f)
        link = "https://hub.example/dl/o123/0?exp=1&sig=abc"
        with patch.object(lark_files.requests, "post") as post:
            ext.send({"ref": "out-link", "chat": "41", "kind": "result", "link": link})
        post.assert_not_called()  # links carry no upload of their own
        req = U.L.messages.PutMessageRequest.FromString(f.client.sent[0].payload)
        self.assertIn(link, req.content.richText.innerText)

    def test_malformed_upload_response_is_not_sent_and_releases_ref(self):
        for endpoint, stage in [
            ("/upload/create", "创建文件上传"),
            ("/upload/part", "上传文件第 1 块"),
            ("/upload/complete", "完成文件上传"),
        ]:
            with self.subTest(endpoint=endpoint):
                directory = tempfile.TemporaryDirectory()
                self.addCleanup(directory.cleanup)
                f = backend()
                ext = extension(directory.name, f)
                ref = "out-malformed" + endpoint.rsplit("/", 1)[-1]
                replies = MalformedUploadResponses(b"PK\x03\x04probe", endpoint)
                with patch.object(lark_files.requests, "post", side_effect=replies):
                    with self.assertRaises(Error) as err:
                        ext.send({"ref": ref, "chat": "41", "files": [blob()]})
                self.assertEqual(err.exception.code, "cannot_send")
                self.assertIn(stage, err.exception.message)
                self.assertIn("消息尚未发送", err.exception.message)
                self.assertNotIn(ref, ext._read_sent())
                self.assertFalse(f.client.sent)

    def test_uncertain_settlement_keeps_the_ref_claim(self):
        class UnsureClient(FakeClient):
            def _gateway_post(self, packet):
                raise requests.ReadTimeout("no answer")

        f = lark.Feishu(U, "feishu", lambda _: None)
        f.client = UnsureClient(answer("123"))
        f.client.auth = SimpleNamespace(region=U.region.get_region("feishu"), cookies={"session": "t"})
        ext = extension(self.data, f)
        files = lark_files.decode_files([blob()])
        with patch.object(lark_files.requests, "post", side_effect=UploadResponses(files[0].content)):
            with self.assertRaises(Error) as err:
                ext.send({"ref": "out-uncertain", "chat": "41", "files": [blob()]})
            self.assertEqual(err.exception.code, "uncertain")
        # The claim stays (no message id), so a retry is told not to resend.
        with self.assertRaises(Error) as again:
            ext.send({"ref": "out-uncertain", "chat": "41", "files": [blob()]})
        self.assertEqual(again.exception.code, "uncertain")

    def test_recall_status_403_keeps_the_ref_claim_without_clearing_it(self):
        # R2 P1-2 end to end: a business-level recall refusal settles
        # uncertain, leaves the durable claim in place and never resends.
        client = RollbackClient(requests.HTTPError("400", response=SimpleNamespace(status_code=400)),
                                delete_status=403)
        f = rollback_backend(client)
        ext = extension(self.data, f)
        payload = [blob("a.zip"), blob("b.bin", b"raw")]
        with patch.object(lark_files.requests, "post", side_effect=UploadResponses(b"raw")):
            with self.assertRaises(Error) as err:
                ext.send({"ref": "out-recall-403", "chat": "41", "files": payload})
            self.assertEqual(err.exception.code, "uncertain")
        self.assertEqual(client.recalled, ["m1"])
        with self.assertRaises(Error) as again:
            ext.send({"ref": "out-recall-403", "chat": "41", "files": payload})
        self.assertEqual(again.exception.code, "uncertain")
        # The retry never reached the gateway: the claim blocked the resend.
        self.assertEqual(client.recalled, ["m1"])
