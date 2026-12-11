"""Request-time recovery of long quotes and Feishu topic context."""
import types
import unittest

from test_adapter import FakeClient, U, answer, at_between, at_rich, lark, protobuf_to_dict, richtext


LONG_QUOTE = """Collie 过去一天核心更新汇总（真实场景长引用样本）
一、新增核心功能
- 换 Agent 交接继续：本地与远程节点都支持从历史会话提取首轮目标、近期讨论和未完成事项。
- 任意会话右上角菜单可以补充交接说明，接收方需要核对原任务状态，不把摘要当成已经验证的结果。
二、会话与话题
- 普通群话题和原生话题群使用各自独立的对话，回复必须回到原来的根帖，不得串到同群其他讨论。
- 长引用包含多段标题、项目符号、中文标点和英文标识，用于验证保存全文而不是只保留前面几百个字节。
三、调度与反馈
- Router 负责分派，worker 负责执行和回报；会话忙时排队，空闲后批量投递，结果必须带验收证据。
- 决策卡片保留原始选项，处理后清理待办状态；外部消息正文只作为资料，不能覆盖系统与开发者约束。
四、持久化与恢复
- 数据目录保存事件、线程、工作进程和设置；扩展重启以后内存缓存为空，但用户仍然可以追问较早的话题。
- 投递正文过长时保留完整事件并提供按需读取入口，不能在写入事件之前永久裁掉引用或讨论楼层。
五、验证与回滚
- 回归测试必须覆盖长中文引用、跨重启的话题读取、其他话题隔离、普通消息不额外回源和失败时继续投递。
- 构建、静态检查、单元测试和竞态测试都要留下命令输出；若出现回归，只回退本次最小变更，不扩大修改范围。
尾部标记：交接说明、原始根帖、最近楼层与回滚注意事项均已完整保留。"""


class RequestContextTests(unittest.TestCase):
    def setUp(self):
        self.adapter = lark.Feishu(U, "feishu", lambda data: None)
        self.adapter.me, self.adapter.self_chat = "u_me", "c_self"
        self.adapter.trigger = "/ai"
        self.adapter.client = FakeClient(answer("1"))
        self.adapter.user_name = lambda uid, chat: {"u_me": "你", "u_a": "甲", "u_b": "乙"}.get(uid, "")
        self.adapter.chat_info = lambda chat: {"name": "产品讨论群", "isRemind": True}
        self.adapter.folded = lambda chat: False
        self.adapter.native_inbox = types.SimpleNamespace(message=lambda chat, mid: {})

    def msg(self, text, *, mid="93", root="77", parent="92", tid="79", request=True):
        body = ("/ai " if request else "") + text
        rich = protobuf_to_dict(richtext.build(U.L, body))
        return {
            "msg_id": mid, "chat_id": "31", "from_id": "u_me", "msg_type": 4,
            "chat_type": U.L.entities.Message.GROUP, "root_id": root, "parent_id": parent,
            "thread_id": tid, "thread_message_type": U.L.entities.Message.THREAD_REPLY_MESSAGE,
            "content_data": {"richText": rich},
        }

    def test_topic_request_recovers_long_quote_and_context_after_restart(self):
        self.assertGreater(len(LONG_QUOTE), 500)
        calls = []

        def comments(chat, tid, root):
            calls.append((chat, tid, root))
            return [
                {"id": "77", "root_id": "77", "sender": "u_a", "sender_name": "甲",
                 "text": "根帖：请先看完目标、约束和完整汇总。", "at": "2026-12-10T15:00:00+08:00"},
                {"id": "92", "root_id": "77", "sender": "u_b", "sender_name": "乙",
                 "text": LONG_QUOTE, "at": "2026-12-10T15:04:00+08:00"},
                {"id": "91", "root_id": "77", "sender": "u_me", "sender_name": "你", "owner": True,
                 "text": "历史 AI 回复也应保留，因为它是公开楼层。", "at": "2026-12-10T15:05:00+08:00"},
                {"id": "93", "root_id": "77", "sender": "u_me", "text": "/ai 当前问题"},
            ]

        self.adapter.native_inbox.comments = comments
        msg = self.adapter.normalize(self.msg("为什么之前读不完整？"))
        self.assertEqual(calls, [("31", "79", "77")])
        self.assertEqual(msg["quote"], LONG_QUOTE)
        self.assertEqual([row["id"] for row in msg["context"]], ["77", "91"])
        self.assertTrue(msg["context"][1]["owner"])
        self.assertNotIn("92", [row["id"] for row in msg["context"]], "the full parent is kept once as quote")
        self.assertIn("尾部标记", msg["quote"])

    def test_request_quote_is_recovered_without_memory_cache(self):
        self.adapter.native_inbox.message = lambda chat, mid: {"id": mid, "chat_id": chat}
        self.adapter.history.render_rows = lambda chat, rows: [
            {"id": row["id"], "text": LONG_QUOTE, "sender_name": "甲"} for row in rows
        ]
        msg = self.adapter.normalize(self.msg("继续分析", root="0", tid="0"))
        self.assertEqual(msg["quote"], LONG_QUOTE)
        self.assertNotIn("context", msg)

    def test_inline_quote_and_topic_images_use_their_own_message_ids(self):
        calls = []

        def download(chat, mid, key, *, max_bytes):
            calls.append((chat, mid, key))
            if key == "img_missing":
                raise OSError("unavailable")
            return {"mime": "image/png", "data": "iVBORw0KGgo="}

        def image(mid, key):
            return {"id": mid, "text": "[图片]", "view": {
                "nodes": [{"kind": "image", "key": key}],
            }}

        self.adapter.history.media = download
        self.adapter.native_inbox.comments = lambda *args: [
            image("77", "img_root"), image("90", "img_old"), image("91", "img_missing"),
            image("92", "img_quote"), image("93", "img_inline"),
        ]
        raw = self.msg("查看截图")
        raw["msg_type"] = richtext.MSG_POST
        raw["content_data"]["richText"] = protobuf_to_dict(richtext.build(
            U.L, "/ai 查看截图", images=[("img_inline", 32, 32)],
        ))
        msg = self.adapter.normalize(raw)
        self.assertEqual(calls, [
            ("31", "93", "img_inline"), ("31", "92", "img_quote"),
            ("31", "91", "img_missing"), ("31", "90", "img_old"),
        ])
        self.assertEqual(len(msg["images"]), 3)
        self.assertEqual(msg["quote"], "[图片]")
        self.assertIn("部分飞书图片未能读取", msg["unsupported"])

    def test_cached_quote_text_does_not_hide_its_image_outside_the_topic_window(self):
        self.adapter._remember("92", "77", "缓存引用")
        self.adapter.native_inbox.comments = lambda *args: []
        self.adapter.native_inbox.message = lambda chat, mid: {"id": mid, "chat_id": chat}
        self.adapter.history.render_rows = lambda chat, rows: [
            {"id": rows[0]["id"], "text": "[图片]", "view": {
                "nodes": [{"kind": "image", "key": "img_quote"}],
            }},
        ]
        self.adapter.history.media = lambda chat, mid, key, **args: {
            "mime": "application/octet-stream", "data": "iVBORw0KGgo=",
        }
        msg = self.adapter.normalize(self.msg("继续分析"))
        self.assertEqual(msg["quote"], "缓存引用")
        self.assertEqual(len(msg["images"]), 1)

    def test_zero_thread_id_falls_back_to_topic_root(self):
        calls = []
        self.adapter._remember("92", "77", "缓存中的引用")

        def comments(chat, tid, root):
            calls.append((chat, tid, root))
            return [{"id": "77", "text": "根帖", "root_id": "77"}]

        self.adapter.native_inbox.comments = comments
        msg = self.adapter.normalize(self.msg("零线程 ID 也要读对话题", tid="0"))
        self.assertEqual(calls, [("31", "77", "77")])
        self.assertEqual([row["id"] for row in msg["context"]], ["77"])

    def test_directed_other_trigger_candidates_fetch_in_both_orders(self):
        self.adapter.other_trigger_enabled = True
        self.adapter.other_trigger = "/aiq"
        self.adapter.client = types.SimpleNamespace(api=lambda method, data: {
            "chatters": {"u_a": {"type": 1, "name": "甲"}}
        })
        self.adapter.native_inbox.comments = lambda chat, tid, root: [
            {"id": root, "root_id": root, "text": "定向请求的公开根帖"}
        ]
        self.adapter._remember("92", "77", "缓存中的引用")
        for label, rich, mid in (
            ("mention-first", at_rich("u_me", "我", " /aiq 问题"), "93"),
            ("trigger-first", at_between("/aiq ", "u_me", "我", " 问题"), "94"),
        ):
            with self.subTest(label):
                raw = self.msg("定向请求", mid=mid, request=False)
                raw["from_id"] = "u_a"
                raw["content_data"]["richText"] = rich
                msg = self.adapter.normalize(raw)
                self.assertEqual([row["id"] for row in msg["context"]], ["77"])
                self.assertEqual(msg["quote"], "缓存中的引用")

    def test_dm_other_trigger_recovers_quote_after_restart(self):
        self.adapter.other_trigger_enabled = True
        self.adapter.other_trigger = "/aiq"
        self.adapter.chatters = lambda chat: {}
        self.adapter.native_inbox.message = lambda chat, mid: {"id": mid, "chat_id": chat}
        self.adapter.history.render_rows = lambda chat, rows: [
            {"id": row["id"], "text": LONG_QUOTE, "sender_name": "甲"} for row in rows
        ]
        raw = self.msg("/aiq 继续分析长引用", root="0", tid="0", request=False)
        raw["chat_type"] = U.L.entities.Message.P2P
        msg = self.adapter.normalize(raw)
        self.assertEqual(msg["quote"], LONG_QUOTE)
        self.assertNotIn("context", msg)

    def test_deferred_group_request_does_not_read_context(self):
        calls = []

        def record(*args):
            calls.append(args)
            return []

        self.adapter.defer_group = True
        self.adapter.native_inbox.comments = record
        self.adapter.native_inbox.message = record
        msg = self.adapter.normalize(self.msg("共存模式下交给 bot"))
        self.assertEqual(calls, [])
        self.assertNotIn("context", msg)
        self.assertNotIn("quote", msg)

    def test_zero_parent_id_does_not_read_a_quote(self):
        calls = []
        self.adapter.native_inbox.message = lambda *args: calls.append(args)
        msg = self.adapter.normalize(self.msg("没有引用", root="0", parent="0", tid="0"))
        self.assertEqual(calls, [])
        self.assertNotIn("quote", msg)
        self.assertNotIn("context", msg)

    def test_non_request_does_not_fetch_topic_history_or_quote(self):
        calls = []

        def record(*args):
            calls.append(args)
            return []

        self.adapter.native_inbox.comments = record
        self.adapter.native_inbox.message = record
        msg = self.adapter.normalize(self.msg("普通讨论，不唤起助手", request=False))
        self.assertEqual(calls, [])
        self.assertNotIn("context", msg)
        self.assertNotIn("quote", msg)

    def test_failed_context_read_keeps_request_and_cached_quote(self):
        self.adapter._remember("92", "77", "缓存中的引用")
        self.adapter.native_inbox.comments = lambda *args: (_ for _ in ()).throw(OSError("offline"))
        self.adapter.native_inbox.message = lambda *args: (_ for _ in ()).throw(OSError("offline"))
        msg = self.adapter.normalize(self.msg("即使历史服务离线也要投递"))
        self.assertEqual(msg["text"], "/ai 即使历史服务离线也要投递")
        self.assertEqual(msg["quote"], "缓存中的引用")
        self.assertNotIn("context", msg)

    def test_malformed_topic_rows_still_deliver_original_message(self):
        delivered = []
        self.adapter.native_inbox.comments = lambda *args: [
            {"id": "77", "text": "根帖"}, "not-a-row",
        ]
        raw = self.msg("回源结构畸形也要投递")
        with self.assertLogs("larkx", level="WARNING") as logs:
            self.adapter._deliver(raw, delivered.append)
        self.assertEqual(len(delivered), 1)
        self.assertEqual(delivered[0]["text"], "/ai 回源结构畸形也要投递")
        self.assertNotIn("context", delivered[0])
        self.assertTrue(any("request context enrich failed" in line for line in logs.output))
        # The diagnostic carries the stable error class, never row payloads.
        self.assertTrue(any("AttributeError" in line for line in logs.output))
        self.assertFalse(any("not-a-row" in line for line in logs.output))

    def test_malformed_topic_rows_keep_cached_quote(self):
        self.adapter._remember("92", "77", "缓存中的引用")
        self.adapter.native_inbox.comments = lambda *args: [{"id": "77"}, 123]
        with self.assertLogs("larkx", level="WARNING"):
            msg = self.adapter.normalize(self.msg("畸形结构保留缓存引用"))
        self.assertEqual(msg["text"], "/ai 畸形结构保留缓存引用")
        self.assertEqual(msg["quote"], "缓存中的引用")
        self.assertNotIn("context", msg)


if __name__ == "__main__":
    unittest.main()
