import assert from "node:assert/strict";
import { test } from "node:test";
import { chromium } from "playwright-core";

// Run against a local, token-authenticated TinyBox. No instances are mutated.
const {
  CHROME_BIN,
  TINYBOX_TOKEN,
  TINYBOX_URL = "http://127.0.0.1:8080",
} = process.env;

test("first-use notice and optional Linux account", async (t) => {
  assert.ok(TINYBOX_TOKEN, "Set TINYBOX_TOKEN for the test service");
  const browser = await chromium.launch(
    CHROME_BIN ? { executablePath: CHROME_BIN } : { channel: "chrome" },
  );
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(10000);
  const button = (name) =>
    page.getByRole("button", { name, exact: true }).first();
  const notice = page.getByRole("dialog", { name: /实例重启/ });
  await page.goto(TINYBOX_URL);
  await page.getByPlaceholder("TINYBOX_TOKEN").fill(TINYBOX_TOKEN);
  assert.equal(await notice.count(), 0);
  await button("进入控制台").click();
  await notice.waitFor();
  assert.match(await notice.innerText(), /\/workspace/);
  assert.match(await notice.innerText(), /系统会重置/);
  assert.match(await notice.innerText(), /实例设置/);
  if (await page.locator(".badge.on").count()) {
    // A late terminal connection must never take keystrokes from the notice.
    await page.getByText("已连接", { exact: true }).waitFor();
    assert.ok(
      await notice.evaluate((el) => el.contains(document.activeElement)),
    );
  }

  // Dismissing the sheet is not an acknowledgement.
  await page.keyboard.press("Escape");
  await notice.waitFor({ state: "hidden" });
  await page.reload();
  await notice.waitFor();
  await button("我知道了").click();
  await page.reload();
  await button("查看重启说明").waitFor();
  assert.equal(await notice.count(), 0);
  await button("查看重启说明").click();
  await notice.waitFor();
  await button("我知道了").click();

  await button("新建实例").click();
  const user = page.getByLabel("实例用户名（可选）");
  const secret = page.getByLabel("实例密码（可选）");
  assert.equal(await user.inputValue(), "");
  assert.ok(await secret.isDisabled());
  await user.fill("coder");
  await secret.fill("unsaved");
  await user.clear();
  assert.equal(await secret.inputValue(), "");
  assert.ok(await secret.isDisabled());

  // A WebView that blocks persistent storage must still be usable.
  await page.setViewportSize({ width: 390, height: 812 });
  await page.addInitScript(() => {
    Object.defineProperty(window, "localStorage", {
      get() {
        throw new DOMException("Blocked", "SecurityError");
      },
    });
  });
  await page.reload();
  await notice.waitFor();
  assert.ok(await notice.evaluate((el) => el.scrollWidth <= el.clientWidth));
  await button("我知道了").click();
  await button("退出登录").click();
  await page.getByPlaceholder("TINYBOX_TOKEN").waitFor();
});
