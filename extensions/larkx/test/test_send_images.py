import base64
import io
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

from test_adapter import FakeClient, U, answer, lark
from PIL import Image
import requests

import lark_images
from main import Extension
from peer import Error


def blob(format="PNG"):
    data = io.BytesIO()
    Image.new("RGB", (12, 8), "blue").save(data, format)
    return {"data": base64.b64encode(data.getvalue()).decode(), "name": "test." + format.lower()}


def backend(receipt=None):
    feishu = lark.Feishu(U, "feishu", lambda _: None)
    feishu.client = FakeClient(receipt if receipt is not None else answer("123"))
    feishu.client.auth = SimpleNamespace(region=U.region.get_region("feishu"), csrf_token="test-csrf",
                                        cookies={"session": "test"})
    return feishu


def extension(tmp_path, f):
    ext = Extension()
    ext.data, ext.account, ext.lark, ext.backend = tmp_path, "example", lark, f
    ext.sent = ext._read_sent()
    return ext


def upload_reply(number=1):
    return SimpleNamespace(status_code=200, text=f"1img_example_{number}")


class ImagePost(unittest.TestCase):
    def test_upload_reads_the_format_and_strips_the_status_marker(self):
        f = backend()
        auth = f.client.auth
        for format in ["PNG", "JPEG", "GIF", "WEBP"]:
            with self.subTest(format=format):
                image, = lark_images.decode_images([blob(format)])
                with patch.object(lark_images.requests, "post", return_value=upload_reply()) as post:
                    self.assertEqual(lark_images.upload(auth, image), ("img_example_1", 12, 8))
                self.assertEqual(post.call_args.args, (auth.region.file_host + "/api/image",))
                request = post.call_args.kwargs
                self.assertEqual(request["files"], {"image": (image.name, image.content, image.mime)})
                self.assertEqual(request["headers"]["X-CSRF-Token"], "test-csrf")
                self.assertEqual(request["cookies"], auth.cookies)
                self.assertFalse(request["allow_redirects"])

    def test_images_use_one_put_with_existing_reply_anchors(self):
        for reply_mode, topic, text, count, expected in [
            ("", False, "", 1, ("", "", False)),
            ("quote", False, "附图", 2, ("21", "21", False)),
            ("create_topic", False, "附图", 1, ("21", "21", True)),
            ("comment", True, "附图", 2, ("19", "21", False)),
            ("publish", True, "", 2, ("", "", False)),
        ]:
            with self.subTest(reply_mode=reply_mode):
                f = backend()
                f.client.thread = topic
                f.native_inbox.message = lambda *_: {
                    "id": "21", "rootId": "19" if topic else "", "chatType": U.L.entities.Message.GROUP,
                    "threadMessageType": U.L.entities.Message.THREAD_REPLY_MESSAGE if topic else None,
                }
                f.chats_now = lambda ids: {ids[0]: {"chatMode": lark.CHAT_TOPICS}}
                anchor = "21" if reply_mode and reply_mode != "publish" else ""
                footer = "AI 尾标" if reply_mode != "publish" else ""
                replies = [upload_reply(i) for i in range(1, count + 1)]
                with patch.object(lark_images.requests, "post", side_effect=replies) as post:
                    self.assertEqual(f.post("41", text, footer, anchor, reply_mode, images=lark_images.decode_images([blob()] * count)), "123")
                packet, = f.client.sent
                req = U.L.messages.PutMessageRequest.FromString(packet.payload)
                self.assertEqual((packet.cmd, req.type, req.chatId), (5, 2, "41"))
                self.assertEqual((req.rootId, req.parentId, req.isReplyInThread), expected)
                self.assertEqual(req.isThreadGroupTopic, reply_mode == "publish")
                self.assertIn(req.cid, f.own_cids)
                rich = req.content.richText
                lines = ([text] if text else []) + ["[图片]"] * count + ([footer] if footer else [])
                self.assertEqual(rich.innerText, "\n".join(lines))
                self.assertEqual(post.call_count, count)
                self.assertEqual(len(rich.imageIds), count)
                for i, eid in enumerate(rich.imageIds, 1):
                    img = U.L.entities.RichTextElement.ImageProperty.FromString(rich.elements.dictionary[eid].property)
                    self.assertEqual((img.originKey, img.token), (f"img_example_{i}",) * 2)
                    self.assertEqual((img.originWidth, img.originHeight), (12, 8))

    def test_upload_requires_an_accepted_image_key(self):
        for status, body in [(302, ""), (403, ""), (200, "1"), (200, "0img_example")]:
            with self.subTest(status=status, body=body):
                f = backend()
                reply = SimpleNamespace(status_code=status, text=body)
                with patch.object(lark_images.requests, "post", return_value=reply):
                    with self.assertRaisesRegex(lark.NotSent, "图片"):
                        f.post("41", "", images=lark_images.decode_images([blob()]))
                self.assertFalse(f.client.sent)


class ImageDelivery(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.data = directory.name

    def test_invalid_images_do_not_claim_ref_or_upload(self):
        png = bytearray(base64.b64decode(blob()["data"]))
        idat = png.index(b"IDAT")
        length = int.from_bytes(png[idat - 4:idat], "big")
        png[idat + 4 + length] ^= 1  # corrupt the IDAT CRC, keeping the PNG header valid
        bad_crc = base64.b64encode(png).decode()
        f = backend()
        ext = extension(self.data, f)
        for invalid, error in [
            ({"data": bad_crc}, "图片内容已损坏"),
            ({"data": None}, "图片内容无法读取"),
            ({"data": 5}, "图片内容无法读取"),
            (None, "图片内容无法读取"),
            ({"data": "!!!"}, "图片内容无法读取"),
            ({"data": "dGV4dA=="}, "飞书仅支持"),
            ({"data": "iVBORw0KGgo="}, "图片内容已损坏"),
            ({"data": "A" * (4 * ((lark_images.IMAGE_MOST + 2) // 3) + 4)}, "单张飞书图片不能超过"),
        ]:
            with self.subTest(error=error), patch.object(lark_images.requests, "post") as post:
                with self.assertRaisesRegex(Error, error) as err:
                    ext.send({"ref": "out", "chat": "41", "images": [blob(), invalid]})
                self.assertEqual(err.exception.code, "cannot_send")
                post.assert_not_called()
                self.assertFalse(Path(ext._sent_file()).exists())
        self.assertFalse(f.client.sent)
        with patch.object(lark_images.requests, "post", return_value=upload_reply()):
            self.assertEqual(ext.send({"ref": "out", "chat": "41", "images": [blob()]}), {"message_id": "123"})

    def test_batch_upload_deadline_does_not_submit_a_message(self):
        f = backend()
        ext = extension(self.data, f)
        request = {"ref": "out", "chat": "41", "images": [blob(), blob(), blob()]}
        with patch.object(lark_images.time, "monotonic", side_effect=[0, 1, 57, 60]), \
                patch.object(lark_images.requests, "post", return_value=upload_reply()) as post:
            with self.assertRaisesRegex(Error, "上传飞书图片超时") as err:
                ext.send(request)
            self.assertEqual(err.exception.code, "cannot_send")
            self.assertEqual([call.kwargs["timeout"] for call in post.call_args_list], [15, 3])
        self.assertFalse(f.client.sent)
        self.assertFalse(ext._read_sent())

    def test_upload_timeout_sends_no_message_and_leaves_ref_retryable(self):
        f = backend()
        ext = extension(self.data, f)
        request = {"ref": "out", "chat": "41", "images": [blob(), blob()]}
        replies = [upload_reply(), requests.ReadTimeout(), upload_reply(), upload_reply(2)]
        with patch.object(lark_images.requests, "post", side_effect=replies) as post:
            with self.assertRaisesRegex(Error, "上传飞书图片失败") as err:
                ext.send(request)
            self.assertEqual(err.exception.code, "cannot_send")
            self.assertFalse(f.client.sent)
            self.assertEqual(extension(self.data, f).send(request), {"message_id": "123"})
            self.assertEqual(extension(self.data, f).send(request), {"message_id": "123"})
            self.assertEqual(post.call_count, 4)
        self.assertEqual(len(f.client.sent), 1)

    def test_ambiguous_put_timeout_does_not_upload_or_send_twice(self):
        f = backend(receipt=requests.ReadTimeout())
        request = {"ref": "out", "chat": "41", "text": "附图", "images": [blob()]}
        with patch.object(lark_images.requests, "post", return_value=upload_reply()) as post:
            for _ in range(2):
                with self.assertRaises(Error) as err:
                    extension(self.data, f).send(request)
                self.assertEqual(err.exception.code, "uncertain")
            self.assertEqual(post.call_count, 1)
        self.assertEqual(len(f.client.sent), 1)

    def test_bound_bot_dm_media_is_rejected(self):
        f = backend()
        ext = extension(self.data, f)
        with patch.object(lark_images.requests, "post") as post:
            with self.assertRaisesRegex(Error, "以本人身份只支持直接发送文字"):
                ext.send({"ref": "bot", "chat": "41", "images": [blob()], "expected_account": "feishu:example"})
            with self.assertRaisesRegex(Error, "以本人身份只支持直接发送文字"):
                ext.send({"ref": "bot-file", "chat": "41", "files": [{"data": base64.b64encode(b"x").decode(),
                                                                        "name": "x.zip"}],
                          "expected_account": "feishu:example"})
        post.assert_not_called()
        self.assertFalse(f.client.sent)
