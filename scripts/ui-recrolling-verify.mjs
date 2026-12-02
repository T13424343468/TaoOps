// 滚动原则验证：矮窗口下侧栏内滚、内容区内滚、表格表头粘顶+分页固定
import { chromium } from "playwright";
import fs from "node:fs";
const BASE = "https://localhost:5241";
const OUT = "/tmp/scroll-shots";
fs.mkdirSync(OUT, { recursive: true });
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

const browser = await chromium.launch({ executablePath: "/usr/local/bin/chromium" });
const ctx = await browser.newContext({ viewport: { width: 1280, height: 620 }, ignoreHTTPSErrors: true }); // 矮窗口
const page = await ctx.newPage();
page.setDefaultTimeout(20000);

await page.goto(BASE, { waitUntil: "domcontentloaded" });
await wait(1200);
const initTab = page.getByText("首次初始化", { exact: true }).first();
if (await initTab.isVisible().catch(() => false)) { await initTab.click(); await wait(800); }
for (const [label, val] of [[/用户名|账号/, "admin"], [/密码/, "Glaze#2026"]]) {
  const loc = page.locator(".ant-form-item:visible", { hasText: label }).locator("input").first();
  if (await loc.isVisible().catch(() => false)) { await loc.fill(val); await wait(300); }
}
const btn = page.locator("button:visible").filter({ hasText: /初始化|创建管理员|登/ }).first();
if (await btn.isVisible().catch(() => false)) { await btn.click(); await wait(2500); }

async function nav(group, label, dwell = 2000) {
  const item = page.getByRole("menuitem", { name: label, exact: true });
  if (!(await item.isVisible().catch(() => false))) {
    await page.getByRole("menuitem", { name: group, exact: true }).click();
    await wait(700);
  }
  await item.click();
  await wait(dwell);
}

// 1. 侧栏滚动：展开全部组，检查侧栏可滚
await page.screenshot({ path: `${OUT}/01-sider-top.png` });
const sider = page.locator(".ant-layout-sider");
const canScroll = await sider.evaluate((el) => el.scrollHeight > el.clientHeight).catch(() => false);
console.log(`[check] sider scrollable: ${canScroll}`);
await sider.evaluate((el) => { el.scrollTop = el.scrollHeight; }).catch(() => {});
await wait(500);
await page.screenshot({ path: `${OUT}/02-sider-bottom.png` });

// 2. 内容区内滚 + 表头粘顶：文件页（有表格）
await nav("数据与文件", "文件");
await page.screenshot({ path: `${OUT}/03-files.png` });
const content = page.locator(".ant-layout-content");
const contentScroll = await content.evaluate((el) => el.scrollHeight > el.clientHeight).catch(() => false);
console.log(`[check] content scrollable: ${contentScroll}`);
// 滚动内容区，检查表头是否粘顶
await content.evaluate((el) => { el.scrollTop = 300; }).catch(() => {});
await wait(500);
const headerSticky = await page.locator(".ant-table-thead").first().evaluate((el) => {
  const r = el.getBoundingClientRect();
  return r.top >= 0 && r.top < 120;
}).catch(() => false);
console.log(`[check] table header sticky: ${headerSticky}`);
await page.screenshot({ path: `${OUT}/04-files-scrolled.png` });

// 3. 数据库页（分页表格）
await nav("数据与文件", "数据库");
await page.screenshot({ path: `${OUT}/05-db.png` });

await browser.close();
console.log("DONE");
