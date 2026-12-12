"""Validate and upload arbitrary files before asking Feishu to send them.

The web file service takes a three-step protobuf upload on the file host:
create -> one request per part -> complete. The upload id returned by create
is also the file key that a type=3 PutMessage carries.
"""
import base64
import binascii
import time
import zlib
from dataclasses import dataclass

import requests
from google.protobuf.message import DecodeError

from lark_conversations import NotSent

FILE_MOST = 100 << 20
PART_SIZE = 4 << 20
PART_TIMEOUT = 120
BATCH_UPLOAD_TIMEOUT = 10 * 60
# pan.CompleteFileUploadRequest.FileType.FILE in the pinned protobuf.
FILE_TYPE = 1
UPLOAD_OK = 0


@dataclass(frozen=True)
class File:
    content: bytes
    mime: str
    name: str

    @property
    def size(self):
        return len(self.content)


def decode_files(blobs):
    if not isinstance(blobs, list):
        raise NotSent("文件内容无法读取")
    files = []
    for blob in blobs:
        if not isinstance(blob, dict) or not isinstance(blob.get("data"), str):
            raise NotSent("文件内容无法读取")
        name = blob.get("name") or ""
        if not name:
            raise NotSent("文件名缺失，无法发送")
        encoded = blob["data"]
        if len(encoded) > 4 * ((FILE_MOST + 2) // 3):
            raise NotSent("单个飞书文件不能超过 100 MiB")
        try:
            content = base64.b64decode(encoded, validate=True)
        except (binascii.Error, ValueError) as e:
            raise NotSent("文件内容无法读取") from e
        if not content:
            raise NotSent("不能发送空文件：%s" % name)
        if len(content) > FILE_MOST:
            raise NotSent("单个飞书文件不能超过 100 MiB")
        files.append(File(content, blob.get("mime") or "", name))
    return files


def _post(auth, path, what, content_type, timeout, **kwargs):
    origin = auth.region.web_origin
    headers = {"Origin": origin, "Referer": origin + "/",
               "User-Agent": "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 "
                             "(KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36",
               "Content-Type": content_type}
    try:
        res = requests.post(auth.region.file_host + path, headers=headers, cookies=auth.cookies,
                            timeout=timeout, allow_redirects=False, **kwargs)
    except requests.RequestException as e:
        raise NotSent("%s失败，消息尚未发送：%s" % (what, e)) from e
    if res.status_code != 200:
        raise NotSent("飞书拒绝%s（HTTP %d），消息尚未发送" % (what, res.status_code))
    return res.content


def _decode(response, content, what):
    try:
        return response.FromString(content)
    except DecodeError as e:
        raise NotSent("%s响应无法解析，消息尚未发送" % what) from e


def upload(auth, pan, file, timeout=PART_TIMEOUT):
    """Upload one file and return the {key, name, size, mime} a file message needs."""
    created = _decode(pan.CreateFileUploadResponse, _post(
        auth, "/upload/create", "创建文件上传", "application/x-protobuf", timeout,
        data=pan.CreateFileUploadRequest(fileType=FILE_TYPE, fileName=file.name,
                                         fileSize=file.size).SerializeToString()), "创建文件上传")
    upload_id = created.uploadId or ""
    if not upload_id:
        raise NotSent("飞书没有返回文件上传标识，消息尚未发送")
    complete = pan.CompleteFileUploadRequest(uploadId=upload_id, fileType=FILE_TYPE,
                                             fileName=file.name, mime=file.mime)
    offset = 0
    part_id = 0
    while offset < file.size:
        chunk = file.content[offset:offset + PART_SIZE]
        offset += len(chunk)
        part_id += 1
        what = "上传文件第 %d 块" % part_id
        part = _decode(pan.UploadFilePartResponse, _post(
            auth, "/upload/part", what, "application/octet-stream", timeout,
            params={"upload_id": upload_id, "part_id": part_id}, data=chunk), what)
        crc = zlib.crc32(chunk)
        if part.partId != part_id or part.crc32 != crc:
            raise NotSent("上传文件第 %d 块校验失败，消息尚未发送" % part_id)
        complete.partToCrc32[part_id] = crc
    result = _decode(pan.CompleteFileUploadResponse, _post(
        auth, "/upload/complete", "完成文件上传", "application/x-protobuf", timeout,
        data=complete.SerializeToString()), "完成文件上传")
    if result.code != UPLOAD_OK:
        raise NotSent("飞书没有确认文件上传（code %s），消息尚未发送" % result.code)
    return {"key": upload_id, "name": file.name, "size": file.size, "mime": file.mime}


def upload_files(auth, pan, files):
    """Finish every upload before PutMessage, so a failed upload never leaves a partial message."""
    deadline = time.monotonic() + BATCH_UPLOAD_TIMEOUT
    uploaded = []
    for file in files:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise NotSent("上传飞书文件超时，消息尚未发送")
        uploaded.append(upload(auth, pan, file, min(PART_TIMEOUT, remaining)))
    return uploaded
