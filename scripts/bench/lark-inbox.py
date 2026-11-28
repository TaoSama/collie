"""Measure the real larkx adapter with an isolated, timed fake Feishu gateway."""

import argparse
from collections import Counter, defaultdict
import json
import math
import os
from pathlib import Path
import sys
from tempfile import TemporaryDirectory
from threading import Lock
import time


class Gateway:
    def __init__(self, proto, delay, chat, kind):
        self.proto = proto
        self.delay = delay
        self.chat = chat
        self.kind = kind
        self.calls = []
        self.lock = Lock()

    def raw(self, i, root=None):
        raw = {
            "id": str(1000 + i), "chatId": self.chat, "fromId": str(2000 + i),
            "type": 4, "createTime": 1_790_000_000 + i,
            "content": self.proto.entities.TextContent(text="Isolated inbox fixture").SerializeToString(),
        }
        if root is not None:
            raw["rootId"] = str(1000 + root)
            raw["threadId"] = str(3000 + root)
        return raw

    def wait(self, method):
        start = time.perf_counter()
        time.sleep(self.delay)
        with self.lock:
            self.calls.append((method, (time.perf_counter() - start) * 1000))

    def get_user_name(self, uid, chat):
        self.wait("GetUserInfo")
        return "成员 " + uid

    def api(self, method, params):
        self.wait(method)
        if method == "chats.PullChatsByIdsRequest":
            return {"chats": {self.chat: {
                "chatMode": 3 if self.kind == "topic" else 1,
                "lastThreadPosition": 11, "lastMessagePosition": 11,
            }}}
        if method == "messages.PullMessagesByPositionsRequest":
            return {"messages": {str(i): self.raw(i) for i in range(12)}}
        if method == "thread.PullThreadsByPositionsRequest":
            roots = {str(1000 + i): self.raw(i) for i in range(12)}
            threads = {str(3000 + i): {"id": str(3000 + i), "rootMessageId": str(1000 + i),
                                      "channelId": self.chat, "replyCount": 1}
                       for i in range(12)}
            replies = {str(1012 + i): self.raw(12 + i, root=i) for i in range(12)}
            return {"rootMessages": roots, "threads": threads, "lastReplyMessages": replies}
        if method == "chats.PullChatChattersByIDsRequest":
            return {"chatters": {str(uid): {"localizedName": "成员 " + str(uid)} for uid in params["chatterIds"]}}
        if method == "reactions.PullReactionsRequest":
            return {}
        if method == "reactions.PullEmojiResourcesV2Request":
            return {}
        if method == "reactions.PullUserMRUReactionsRequest":
            return {"userMruReactions": ["THUMBSUP"]}
        raise AssertionError(method)


def percentiles(values):
    values = sorted(values)
    return [round(values[math.ceil(len(values) * p) - 1], 1) for p in (0.5, 0.95)]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--upstream", default=os.environ.get("LARKX_UPSTREAM"), help="directory containing pinned larkx/")
    parser.add_argument("--adapter", type=Path, default=Path(__file__).resolve().parents[2] / "extensions/larkx/pkg/adapter")
    parser.add_argument("--rtt-ms", type=float, default=120)
    parser.add_argument("--samples", type=int, default=5)
    parser.add_argument("--case", choices=("all", "plain", "topic", "profiles"), default="all")
    args = parser.parse_args()
    if not args.upstream or args.samples < 1 or not math.isfinite(args.rtt_ms) or args.rtt_ms < 0:
        parser.error("--upstream, positive --samples and nonnegative --rtt-ms are required")
    sys.path.insert(0, str(args.adapter))
    import lark

    summary = {}
    with TemporaryDirectory() as tmp:
        upstream = lark.load_upstream(args.upstream, tmp, "feishu")
        cases = ("plain", "topic", "profiles") if args.case == "all" else (args.case,)
        for kind in cases:
            elapsed, by_call = [], defaultdict(list)
            for _ in range(args.samples):
                adapter = lark.Feishu(upstream, "feishu", lambda _: None)
                gateway = Gateway(upstream.L, args.rtt_ms / 1000, "31", kind)
                adapter._set_client(gateway)
                try:
                    started = time.perf_counter()
                    if kind == "profiles":
                        names = adapter.native_inbox._reaction_names("31", {"9000"})
                        adapter.user_pictures("31", {"9000"})
                        assert names["9000"] == "成员 9000"
                    else:
                        result = adapter.inbox_recent("31")
                    elapsed.append((time.perf_counter() - started) * 1000)
                    if kind != "profiles":
                        expected = 24 if kind == "topic" else 12
                        assert len(result["messages"]) == expected
                        assert all(row.get("sender_name") for row in result["messages"])
                        assert result["lark"]["topic_mode"] == (kind == "topic")
                    calls = Counter(name for name, _ in gateway.calls)
                    for name, ms in gateway.calls:
                        by_call[name].append(ms)
                finally:
                    adapter._set_client(None)
            summary[kind] = {
                "adapter_ms": percentiles(elapsed),
                "calls_per_cold_open": dict(sorted(calls.items())),
                "per_call_ms": {name: percentiles(ms) for name, ms in sorted(by_call.items())},
            }
    print(json.dumps(summary, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
