#!/bin/sh
# Builds the browser-only demo into docs/demo/: the real web app plus
# scripts/demo/demo.js, which answers its API with made-up data.
#
#   sh scripts/demo.sh
set -eu
cd "$(dirname "$0")/.."
out=docs/demo
rm -rf "$out" && mkdir -p "$out"
cp -R web/vendor web/fonts web/imgedit.js web/icons.js web/threads.js web/tasks.js web/machines.js web/ext.js web/lark-bot-settings.js web/header_status.js web/workbench.js web/workbench-views.js web/workbench-shell.js web/workbench-today.js web/workbench-triage.js web/workbench-add.js web/workbench-text.js web/workbench-readouts.js web/workbench-tools.js web/wheel.js web/screencache.js web/markdown.js web/rich-content.js web/rich-text.js web/rich-text.css web/rich-diagram.js web/chat-unread.js web/highlight.js web/app.css web/skins.css web/icon.svg web/icon-512.png "$out/"
cp web/share.css web/share-storage.js web/share.js "$out/"
cp web/diagnostics.js web/diagnostics.css web/machine-disk.js web/machine-disk.css web/delivery-receipts.js web/delivery-receipts.css web/html-selection.js web/file-quotes.js web/file-quotes.css web/html-viewer.html web/media.css web/inbox-message.css web/inbox-message.js web/inbox-lark.js web/inbox-list.js web/inbox-filters.js web/inbox-history.js web/inbox-read-progress.js web/inbox-github.js web/inbox-github.css web/workbench.css web/workbench-view.css web/workbench-today.css web/workbench-triage.css web/workbench-tools.css web/icons.css "$out/"
cp web/workbench-messages.js web/workbench-messages.css "$out/"
cp scripts/demo/demo.js scripts/demo/assistant.js scripts/demo/demo-qr.png scripts/demo/bench-pagination.html "$out/"
# Extension icons with their licenses, which the hub hands out from the manifests (extensions/*/icon.*).
mkdir "$out/ext-icons" && for f in extensions/*/icon.png extensions/*/icon.svg; do
  id=$(basename "$(dirname "$f")"); cp "$f" "$out/ext-icons/$id.${f##*.}"; cp "extensions/$id/icon.LICENSE" "$out/ext-icons/$id.LICENSE"
done
cp scripts/demo/github.svg scripts/demo/github.LICENSE "$out/ext-icons/"
# Use paths relative to the demo directory when serving it on GitHub Pages.
sed -e 's#src="/icon.svg"#src="icon.svg"#g' -e 's#"/api/qr?text=#"demo-qr.png?text=#g' \
    -e '/^  boot();$/i\
  window.collieDemoTalk = (role, text) => talkHTML({ role, id: "", text }, {});
' web/app.js > "$out/app.js"
# Observe the real assistant submission at its accepted-response boundary.
sed -e 's/await send(request.id ? module() : null, request.text, question);/const ack = await send(request.id ? module() : null, request.text, question);/' \
    -e '/^          sent.hidden = false;$/a\
          window.collieDemoAssistantSent(ack, question, request.id, request.controller.signal);
' web/workbench-tools.js > "$out/workbench-tools.js"
sed '/^      send: (m, text, question) => api("\/api\/super\/say", { body: {$/a\
        ...(question ? { demo_assistant: true } : {}),
' web/workbench.js > "$out/workbench.js"
sed -e 's#href="/#href="#g' -e 's#src="/#src="#g' \
    -e 's#<script src="vendor/katex/katex.min.js"></script>#<script src="demo.js"></script>\n<script src="assistant.js"></script>\n<script src="vendor/katex/katex.min.js"></script>#' \
    -e 's#<title>Collie</title>#<title>Collie 演示</title>#' \
    -e '/rel="manifest"/d' web/index.html > "$out/index.html"
cat >> "$out/app.css" <<'CSS'

/* demo only */
.demo-badge { position: fixed; right: 12px; bottom: calc(12px + env(safe-area-inset-bottom)); z-index: 999; font: 500 12px/1 var(--sans); padding: 7px 10px; border-radius: 999px; background: var(--fg); color: var(--bg); text-decoration: none; opacity: .85; }
.demo-badge:hover { opacity: 1; }
body:has(.conv-dock) .demo-badge { bottom: calc(182px + env(safe-area-inset-bottom)); }
body:has(#v-wb.wb-messages-open:not([hidden])) .demo-badge { bottom: 2px; padding: 3px 5px; color: var(--t-meta); background: var(--bg); }
body:has(#wb-assistant[open]) .demo-badge { bottom: calc(72px + env(safe-area-inset-bottom)); }
#wb-assistant-sent:has(.demo-assistant-thread) > :is(#wb-assistant-sent-question, p[role="status"]) { display: none; }
.demo-assistant-thread, .demo-assistant-turn { display: grid; gap: 12px; }
.demo-assistant-thread { margin-block-end: 12px; }
.demo-assistant-turn .mine { display: flex; justify-content: flex-end; }
.demo-assistant-turn .say + .say { margin-block-start: 12px; }
.demo-assistant-turn:is([data-demo-assistant-state="waiting"], [data-demo-assistant-state="timeout"]) .msg.assistant { color: var(--t-meta); }
@media (max-width: 760px), (max-height: 500px) and (pointer: coarse) {
  body:has(#v-wb:not([hidden])) .demo-badge { bottom: calc(68px + env(safe-area-inset-bottom)); }
  body:has(#v-wb.wb-triage-open:not([hidden])) .demo-badge { bottom: calc(120px + env(safe-area-inset-bottom)); }
  body:has(#v-wb.wb-messages-open:not(.inbox-detail-open, [hidden])) .demo-badge { bottom: calc(68px + env(safe-area-inset-bottom)); }
  body:has(#v-wb.wb-messages-open.inbox-detail-open:not([hidden])) .demo-badge { top: calc(52px + env(safe-area-inset-top)); bottom: auto; }
  body:has(.qbar:not([hidden]), .qt-menu:not([hidden]), .qd:not([hidden]), .toast.has-act) .demo-badge { bottom: auto; top: max(52px, env(safe-area-inset-top)); }
}
CSS
echo "built $out"
