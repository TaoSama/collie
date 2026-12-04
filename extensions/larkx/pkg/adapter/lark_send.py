"""Build and submit a Feishu chat post, including its optional images."""
import richtext
from lark_conversations import DOC_CHAT, NotSent
from lark_images import decode_images, upload

CMD_PUT_MESSAGE = 5


class FeishuSending:
    def post(self, chat, markdown, footer="", reply_to="", reply_mode="", *, images=()):
        """Sends a post; its message id. Raises NotSent or Unsure."""
        client = self.client
        if client is None:
            raise NotSent("没有登录")
        if str(chat).startswith(DOC_CHAT):
            raise NotSent("文档评论暂时只收不回")
        U = self.U
        req = U.L.messages.PutMessageRequest()
        req.type = richtext.MSG_POST
        req.chatId = str(chat)
        req.cid = U.ids.generate_request_cid()
        req.isNotified = True
        req.version = 1
        if reply_to or reply_mode:
            try:
                if reply_mode:
                    self.native_inbox.prepare_reply(req, chat, reply_to, reply_mode)
                else:
                    with self._mu:
                        cached = self.recent.get(reply_to)
                    if cached is None:
                        self.native_inbox.prepare_reply(req, chat, reply_to, "comment")
                        req.parentId = req.rootId
                    else:
                        req.rootId = req.parentId = cached[0] or reply_to
                        # A topic group takes the reply without isReplyInThread.
                        req.isReplyInThread = not client.is_thread_chat(chat)
            except Exception as e:
                raise NotSent(str(e)) from e
        uploaded = [upload(client.auth, image) for image in decode_images(images)]
        if self.client is not client:
            raise NotSent("飞书登录会话已变更")
        req.content.richText.CopyFrom(richtext.build(U.L, markdown, footer, emojis=self.emojis, images=uploaded))
        self._record_own_cid(req.cid)
        try:
            return self._put(U.builders.wrap_packet(CMD_PUT_MESSAGE, req, U.ids.generate_long_request_id()), client=client)
        finally:
            if reply_mode:
                self.history.invalidate(chat)
                self.native_inbox.invalidate(chat)
