"""Cover the card shapes that are delivered to inbox history."""
import json
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import Mock

from test_adapter import U

import message_view
from history import History
from peer import Error


class CardViewTest(unittest.TestCase):
    def test_packed_card_structure_and_interactions(self):
        fixture = Path(__file__).with_name("fixtures") / "card-v2-packed.json"
        data = json.loads(fixture.read_text(encoding="utf-8"))
        for field in ("jsonCard", "jsonAttachment"):
            data[field] = json.dumps(data[field])
        view, _ = message_view.describe(U, {"msg_type": message_view.CARD, "content_data": data})
        self.assertEqual((view["title"], view["tone"]), ("日报示例", "turquoise"))
        panel, disclosure, cols, select, unsupported = view["nodes"]
        self.assertEqual((panel["kind"], panel["background"], panel["border"]), ("panel", "blue-50", "blue-200"))
        lead, bullets = panel["children"]
        self.assertEqual(lead["children"][0]["tone"], "bold")
        self.assertEqual(bullets["kind"], "list")
        first, second = bullets["children"]
        self.assertEqual(first["children"][0]["text"], "第一项 ")
        self.assertEqual(first["children"][1]["url"], "https://example.org/details")
        self.assertEqual(first["children"][2]["kind"], "ordered")
        self.assertEqual(second["children"][0]["text"], "第二项")
        self.assertEqual(disclosure["kind"], "disclosure")
        self.assertFalse(disclosure.get("expanded", False))
        self.assertEqual(disclosure["expanded_title"], "收起详情")
        self.assertEqual(disclosure["children"], [message_view.node("image", "趋势图", key="img_v3_test_chart")])
        self.assertEqual(cols["layout"], "stretch")
        left, right = cols["children"]
        self.assertEqual((left["weight"], right["weight"]), (2, 1))
        self.assertEqual(left["children"][0]["url"], "https://example.org/dashboard")
        self.assertEqual(right["children"][0]["action"], "sample-report")
        self.assertEqual(right["children"][0]["text"], "查看报告")
        self.assertEqual(select["placeholder"], "forbidden")
        self.assertEqual(select["value"], "0")
        self.assertTrue(select["options"][2]["disabled"])
        self.assertEqual(select["confirm_title"], "确认设置静默？")
        self.assertEqual(select["action"], "sample-mute")
        self.assertTrue(unsupported["disabled"])
        self.assertNotIn("action", unsupported)

    def test_card_json_v2_uses_web_links_and_image_keys(self):
        data = {"jsonCard": {"schema": "2.0", "body": {"elements": [
            {"tag": "button", "text": {"content": "查看"},
             "behaviors": [{"type": "open_url", "default_url": "https://example.org/view"}]},
            {"tag": "button", "text": "打开", "multi_url": {"pc_url": "https://example.org/open"}},
            {"tag": "button", "text": "提交", "behaviors": [{"type": "callback", "value": {"id": "sample"}}]},
            {"tag": "img_combination", "combination_mode": "double", "img_list": [
                {"img_key": "img_example_1"}, {"image_key": "img_example_2"},
            ]},
            {"tag": "collapsible_panel", "expanded": True, "header": {"title": {"content": "详情"}},
             "elements": [{"tag": "markdown", "content": "- 一项\n- 另一项"}]},
        ]}}}
        view, _ = message_view.describe(U, {"msg_type": message_view.CARD, "content_data": data})
        first, second, callback, images, panel = view["nodes"]
        self.assertEqual(first["url"], "https://example.org/view")
        self.assertEqual(second["url"], "https://example.org/open")
        self.assertTrue(callback["disabled"])
        self.assertEqual([n["key"] for n in images["children"]], ["img_example_1", "img_example_2"])
        self.assertTrue(panel["expanded"])
        self.assertEqual(panel["children"][0]["text"], "- 一项\n- 另一项")

    def test_message_resource_errors_distinguish_permissions_and_expiry(self):
        from requests import HTTPError, Response

        source = Mock()
        source.message_resource_url.return_value = "https://example.org/img"
        auth = SimpleNamespace(region=SimpleNamespace(file_host="https://example.org"))
        history = History(SimpleNamespace(client=SimpleNamespace(auth=auth), U=SimpleNamespace(media=source)), None)
        for status, code in ((403, "media_forbidden"), (410, "media_unavailable")):
            with self.subTest(status=status):
                response = Response()
                response.status_code = status
                source.download.side_effect = HTTPError(response=response)
                with self.assertRaises(Error) as err:
                    history.media("123", "456", "img_example")
                self.assertEqual(err.exception.code, code)
                source.message_resource_url.assert_called_with("456", "img_example", "123", host="https://example.org")
