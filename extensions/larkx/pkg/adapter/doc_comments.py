"""Shared validation for document web comments."""
import json
import re
from urllib.parse import urlsplit

MAX_REPLY_TEXT = 4000
MAX_LINK_URL = 2048
ID = re.compile(r"[A-Za-z0-9_-]{1,128}\Z")


def _web_url(value):
    if not isinstance(value, str) or len(value) > MAX_LINK_URL:
        return ""
    if re.search(r"[\s\x00-\x1f\x7f-\x9f\ufeff]", value):
        return ""
    try:
        url = urlsplit(value)
        if url.scheme in ("https", "http") and url.hostname and url.username is None:
            return value
    except ValueError:
        return ""
    return ""


def _block_id(item, token):
    raw = (item.get("relation") or {}).get("relation") or "{}"
    try:
        relation = json.loads(raw) if isinstance(raw, str) else raw
        position = relation.get("positionInfo") or {}
        if any(position.get(key) and position[key] != token for key in ("documentID", "documentId", "docToken")):
            return ""
        block = position.get("blockID") or ""
        return block if ID.fullmatch(block) else ""
    except (ValueError, TypeError, AttributeError):
        return ""
