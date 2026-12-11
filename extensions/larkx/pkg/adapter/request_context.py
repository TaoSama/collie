"""Source reads needed only for request candidates, never ordinary group traffic."""
import logging
import time

import lark_inbox
import richtext
from history import MEDIA_MOST
from lark_conversations import CHAT_P2P, REQUEST_FRESH, is_request

log = logging.getLogger("larkx")
REQUEST_IMAGES = 4


def enrich(adapter, msg, out):
    """Recover a complete quote and same-topic history without losing the push on failure."""
    try:
        _enrich(adapter, msg, out)
    except Exception as exc:
        # The read succeeded but the rows are not the expected structure.
        # Quick dedup already marked this message, so aborting normalize here
        # would drop the push forever; deliver the original message instead.
        # Log the stable error class only: structural accessors never embed
        # tokens or raw payloads in the exception type name.
        log.warning("request context enrich failed mid=%s: %s",
                   str(msg.get("msg_id") or ""), type(exc).__name__)


def _enrich(adapter, msg, out):
    deferred = adapter.defer_group and msg.get("chat_type") != CHAT_P2P
    if out.get("updated") or adapter.ignored or deferred or not _candidate(adapter, out):
        return
    created = int(msg.get("create_time") or 0)
    created = created / 1000 if created > 10 ** 12 else created
    if created and time.time() - created > REQUEST_FRESH:
        return

    chat = str(msg.get("chat_id") or "")
    mid = str(msg.get("msg_id") or "")
    parent = lark_inbox.raw_id(msg.get("parent_id"))
    root = str(out.get("root_id") or "")
    rows = []
    quoted = None
    if root and root != mid and adapter.group_topics:
        try:
            rows = adapter.native_inbox.comments(chat, str(out.get("thread_id") or "") or root, root)
        except Exception as exc:
            log.warning("request topic context %s: %s", mid, exc)
        else:
            quoted = next((row for row in rows if str(row.get("id") or "") == parent), None) if parent else None

    if parent and quoted is None:
        try:
            raw = adapter.native_inbox.message(chat, parent)
            quoted = next(iter(adapter.history.render_rows(chat, [raw])), None)
        except Exception as exc:
            log.warning("request quote %s: %s", mid, exc)

    if quoted and not out.get("quote") and _row_text(quoted):
        out["quote"] = _row_text(quoted)
    context = _context_rows(rows, mid, parent if out.get("quote") else "")
    if context:
        out["context"] = context
    _recover_images(adapter, chat, out, [out, quoted, *reversed(rows)])


def _image_keys(nodes):
    for node in nodes:
        if node.get("kind") == "image" and node.get("tone") != "sticker":
            yield node.get("key") or ""
        yield from _image_keys(node.get("children") or [])


def _recover_images(adapter, chat, out, rows):
    # Prioritize the request and its quote. Bound both network work and the
    # combined base64 image data in the single channel.receive frame.
    seen = set()
    images = []
    remaining = MEDIA_MOST
    incomplete = False
    for row in rows:
        if not row:
            continue
        source = str(row.get("id") or "")
        view = row.get("view") or {}
        # Forwarded rows can have different resource owners.
        if view.get("kind") == "forward":
            continue
        for key in _image_keys(view.get("nodes") or []):
            if (source, key) in seen:
                continue
            if not key or len(seen) >= REQUEST_IMAGES or remaining < 3:
                incomplete = True
                continue
            seen.add((source, key))
            try:
                blob = adapter.history.media(chat, source, key, max_bytes=remaining)
                data = blob["data"]
                mime = blob["mime"]
                if not data or not (mime.startswith("image/") or mime == "application/octet-stream"):
                    incomplete = True
                    continue
            except Exception as exc:
                log.warning("request image %s: %s", source, exc)
                incomplete = True
                continue
            remaining -= (len(data) // 4) * 3
            images.append(blob)
    if images:
        out["images"] = images
    if incomplete:
        out.setdefault("unsupported", []).append("部分飞书图片未能读取")


def _candidate(adapter, out):
    text = str(out.get("text") or "")
    mentions = out.get("mentions") or []
    trigger = adapter.trigger or "/ai"
    if adapter.other_trigger_enabled and richtext.mention_after_trigger(text, mentions, trigger):
        return False
    if out.get("mention") or is_request(text, trigger):
        return True
    if adapter.other_trigger_enabled and is_request(text, adapter.other_trigger):
        return True
    # Either word order is valid for directed group requests. This conservative
    # candidate superset leaves every permission decision to the hub.
    return adapter.other_trigger_enabled and any(row.get("target") == "self" for row in mentions)


def _context_rows(rows, current, quoted):
    out = []
    seen = set()
    for row in rows:
        mid = str(row.get("id") or "")
        text = _row_text(row)
        if not mid or mid == current or mid == quoted or mid in seen or not text:
            continue
        seen.add(mid)
        out.append({
            "id": mid, "sender": str(row.get("sender") or ""),
            "sender_name": str(row.get("sender_name") or ""),
            "owner": bool(row.get("owner")),
            "at": str(row.get("at") or ""), "text": text,
        })
    return out


def _row_text(row):
    return str(row.get("text") or row.get("preview") or "").strip()
