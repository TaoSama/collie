"""Validate outgoing image blobs before asking Feishu to store them."""
import base64
import binascii
import io
import time
from dataclasses import dataclass

import requests

from card_view import media_key
from lark_conversations import NotSent

IMAGE_MOST = 10 << 20
BATCH_MOST = 20 << 20
UPLOAD_TIMEOUT = 15
BATCH_UPLOAD_TIMEOUT = 60
UPLOAD_OK = "1"
FORMATS = {"PNG": "image/png", "JPEG": "image/jpeg", "GIF": "image/gif", "WEBP": "image/webp"}


@dataclass(frozen=True)
class Image:
    content: bytes
    mime: str
    name: str
    width: int
    height: int


def decode_image(content, name):
    from PIL import Image as PILImage

    try:
        with PILImage.open(io.BytesIO(content), formats=list(FORMATS)) as decoded:
            width, height = decoded.size
            if width <= 0 or height <= 0:
                raise ValueError("invalid image dimensions")
            mime = FORMATS[decoded.format]
            decoded.verify()
    except (OSError, ValueError, SyntaxError, EOFError, PILImage.DecompressionBombError) as e:
        raise NotSent("飞书仅支持 PNG、JPEG、GIF 和 WebP 图片，或图片内容已损坏") from e
    return Image(content, mime, name, width, height)


def decode_images(blobs):
    if not isinstance(blobs, list):
        raise NotSent("图片内容无法读取")
    images, total = [], 0
    for blob in blobs:
        if not isinstance(blob, dict) or not isinstance(blob.get("data"), str):
            raise NotSent("图片内容无法读取")
        encoded = blob["data"]
        if len(encoded) > 4 * ((IMAGE_MOST + 2) // 3):
            raise NotSent("单张飞书图片不能超过 10 MiB")
        try:
            content = base64.b64decode(encoded, validate=True)
        except (binascii.Error, ValueError) as e:
            raise NotSent("图片内容无法读取") from e
        if len(content) > IMAGE_MOST:
            raise NotSent("单张飞书图片不能超过 10 MiB")
        total += len(content)
        if total > BATCH_MOST:
            raise NotSent("一次发送的飞书图片合计不能超过 20 MiB")
        images.append(decode_image(content, blob.get("name") or "image"))
    return images


def upload(auth, image, timeout=UPLOAD_TIMEOUT):
    """The file service stores the image and returns its key as plain text."""
    origin = auth.region.web_origin
    headers = {"Origin": origin, "Referer": origin + "/", "X-CSRF-Token": auth.csrf_token or ""}
    try:
        res = requests.post(
            auth.region.file_host + "/api/image", headers=headers, cookies=auth.cookies,
            files={"image": (image.name, image.content, image.mime)}, timeout=timeout,
            allow_redirects=False,
        )
    except requests.RequestException as e:
        raise NotSent("上传飞书图片失败，消息尚未发送") from e
    if not 200 <= res.status_code < 300:
        raise NotSent("飞书拒绝图片上传（HTTP %d）" % res.status_code)
    body = res.text.strip()
    key = body[1:]
    if not body.startswith(UPLOAD_OK) or not key.startswith("img_") or not media_key(key):
        raise NotSent("飞书没有返回图片键，消息尚未发送")
    return key, image.width, image.height


def upload_images(auth, images):
    """Finish the batch before PutMessage, within the host's image send budget."""
    deadline = time.monotonic() + BATCH_UPLOAD_TIMEOUT
    uploaded = []
    for image in images:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise NotSent("上传飞书图片超时，消息尚未发送")
        uploaded.append(upload(auth, image, min(UPLOAD_TIMEOUT, remaining)))
    if time.monotonic() >= deadline:
        raise NotSent("上传飞书图片超时，消息尚未发送")
    return uploaded
