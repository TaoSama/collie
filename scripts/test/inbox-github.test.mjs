import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const window = {};
const context = vm.createContext({
  window, AbortController, URL,
  matchMedia: () => ({ matches: false }),
  collieIcons: { svg: () => "" },
  collieExt: { logo: () => "" },
});
for (const file of ["markdown.js", "rich-content.js", "inbox-github.js"]) {
  vm.runInContext(readFileSync(new URL(`../../web/${file}`, import.meta.url), "utf8"), context);
}

async function renderDetail(detail) {
  const item = {
    id: "example/shop/issues/7", repo: "example/shop", number: 7, type: "Issue",
    title: "Example", why: "仓库有新建的 Issue", kind: "new_issue", version: "1", needs_me: true,
  };
  const stage = { closest: () => null };
  const root = {
    addEventListener() {},
    querySelector: (selector) => selector === ".gh-stage" ? stage : null,
  };
  const inbox = window.collieGitHubInbox.bind(root, {
    api: async (url, { body }) => {
      assert.equal(url, "/api/inbox/channel/github/detail");
      assert.equal(body.id, item.id);
      assert.equal(body.login, "owner");
      return detail;
    },
    active: () => true,
    esc: window.collieMarkdown.esc,
    shortTime: () => "",
  });
  inbox.draw({ on: true, view: { at: "now", login: "owner", items: [item] } }, { help: "", nav: "" });
  await new Promise(setImmediate);
  return stage.innerHTML;
}

test("GitHub detail renders Markdown from the detail response as external content", async () => {
  const html = await renderDetail({
    state: "open",
    body: "<!-- template note -->\n\n**Steps**\n\n- Open the inbox.\n\n<img src=x>",
    activity: [{ actor: "alice", text: "Updated the issue" }],
  });
  assert.match(html, /class="gh-sec gh-body"[\s\S]*<strong>Steps<\/strong>[\s\S]*<li>Open the inbox\.<\/li>/);
  assert.match(html, /&lt;img src=x&gt;[\s\S]*最近动态[\s\S]*Updated the issue/);
  assert.doesNotMatch(html, /template note|<img\b/);
});

test("GitHub detail without a description omits the body section", async () => {
  for (const body of [undefined, "", "  \n <!-- template only --> \n"]) {
    const html = await renderDetail({ state: "open", body });
    assert.match(html, /开放中/);
    assert.doesNotMatch(html, /gh-body/);
  }
});
