// Real-browser regression for the external assistant action row. Set
// COLLIE_TEST_CDP and COLLIE_TEST_PLAYWRIGHT to run against the built demo.
import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { cdpEndpoint, connectBrowser, openDemoPage } from "./activity-log-browser-harness.mjs";

const skip = !cdpEndpoint;
let browser;
before(async () => {
  if (cdpEndpoint) browser = await connectBrowser();
});
after(async () => {
  if (browser) await browser.close();
});

async function actionGeometry(page) {
  return page.evaluate(() => {
    const shares = document.querySelectorAll("#x-thread .ext-msg-wrap:not(.is-user) .share-card-btn");
    const share = shares[shares.length - 1];
    if (!(share instanceof HTMLElement)) throw new Error("share button missing");
    const wrap = share.closest(".ext-msg-wrap");
    const copy = wrap.querySelector(".msg-act-pill");
    const row = wrap.querySelector(".msg-acts");
    const s = share.getBoundingClientRect();
    const c = copy.getBoundingClientRect();
    const hit = document.elementFromPoint(s.x + s.width / 2, s.y + s.height / 2);
    return {
      rows: wrap.querySelectorAll(".msg-acts").length,
      nestedRows: wrap.querySelectorAll(".msg .msg-acts").length,
      shareHit: hit?.closest(".share-card-btn") === share,
      rowHeight: row.getBoundingClientRect().height,
      copyHeight: c.height,
      overlapWidth: Math.max(0, Math.min(s.right, c.right) - Math.max(s.left, c.left)),
      overlapHeight: Math.max(0, Math.min(s.bottom, c.bottom) - Math.max(s.top, c.top)),
      coarse: matchMedia("(pointer: coarse)").matches,
      hoverNone: matchMedia("(hover: none)").matches,
    };
  });
}

async function verifyActions({ width, height, mobile }) {
  const { context, page } = await openDemoPage(browser, { width, height, mobile, hash: "#/x/x1" });
  const errors = [];
  page.on("pageerror", (err) => errors.push(err.message));
  try {
    const share = page.locator("#x-thread .ext-msg-wrap:not(.is-user) .share-card-btn").last();
    await share.waitFor({ state: "attached", timeout: 20000 });
    const wrap = share.locator("xpath=ancestor::div[contains(@class,'ext-msg-wrap')][1]");
    await share.evaluate((el) => el.scrollIntoView({ block: "center", behavior: "instant" }));
    if (!mobile) {
      await wrap.hover({ position: { x: 12, y: 12 } });
      await page.waitForTimeout(100);
    }
    const geo = await actionGeometry(page);
    assert.equal(geo.rows, 1);
    assert.equal(geo.nestedRows, 0);
    assert.equal(geo.shareHit, true);
    assert.equal(geo.overlapWidth * geo.overlapHeight, 0);
    if (mobile) {
      assert.equal(geo.coarse, true);
      assert.equal(geo.hoverNone, true);
      assert.ok(geo.rowHeight >= 44);
      assert.ok(geo.copyHeight >= 44);
    } else {
      assert.equal(geo.coarse, false);
      assert.ok(geo.rowHeight < 44);
    }

    if (mobile) await share.tap();
    else await share.click();
    const modal = page.locator("#share-card-modal");
    await modal.waitFor({ state: "visible", timeout: 20000 });
    assert.equal(await modal.evaluate((el) => el.open), true);
    await page.locator("#sc-modal-close").click();
    await modal.waitFor({ state: "hidden" });

    const copy = page.locator("#x-thread .ext-msg-wrap:not(.is-user) .msg-act-pill").last();
    if (mobile) await copy.tap();
    else await copy.click();
    await page.waitForFunction(() => {
      const buttons = document.querySelectorAll("#x-thread .ext-msg-wrap:not(.is-user) .msg-act-pill");
      return buttons[buttons.length - 1]?.classList.contains("copied");
    });
    assert.deepEqual(errors, []);
  } finally {
    await context.close();
  }
}

test("desktop external share and copy actions are hittable and clickable", { skip }, async () => {
  await verifyActions({ width: 1280, height: 900, mobile: false });
});

test("mobile external share and copy actions are hittable and clickable", { skip }, async () => {
  await verifyActions({ width: 390, height: 844, mobile: true });
});
