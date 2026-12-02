// 整改后界面截图：首次初始化→登录→关键页截图
import { chromium } from "playwright";
import fs from "node:fs";

const BASE = "https://localhost:5241";
const OUT = "/tmp/glaze-shots";
fs.mkdirSync(OUT, { recursive: true });
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

const browser = await chromium.launch({ executablePath: "/usr/local/bin/chromium" });
const ctx = await browser.newContext({ viewport: { width: 1280, height: 720 }, ignoreHTTPSErrors: true });
const page = await ctx.newPage();
page.setDefaultTimeout(20000);

await page.goto(BASE, { waitUntil: "domcontentloaded" });
await wait(1500);

// 首次初始化：切到「首次初始化」标签创建 admin
const initTab = page.getByText("首次初始化", { exact: true }).first();
if (await initTab.isVisible().catch(() => false)) { await initTab.click(); await wait(800); }
// 通用填表：只填可见输入框（页面存在隐藏的重复表单，须按可见性过滤）
for (const [label, val] of [[/用户名|账号/, "admin"], [/密码/, "Glaze#2026"]]) {
  const loc = page.locator(".ant-form-item:visible", { hasText: label }).locator("input").first();
  if (await loc.isVisible().catch(() => false)) { await loc.fill(val); await wait(300); }
}
const loginBtn = page.locator("button:visible").filter({ hasText: /初始化|创建管理员|登/ }).first();
if (await loginBtn.isVisible().catch(() => false)) { await loginBtn.click(); await wait(2500); }
await page.screenshot({ path: `${OUT}/00-after-login.png` });

async function nav(group, label, dwell = 2200) {
  const item = page.getByRole("menuitem", { name: label, exact: true });
  if (!(await item.isVisible().catch(() => false))) {
    await page.getByRole("menuitem", { name: group, exact: true }).click();
    await wait(700);
  }
  await item.click();
  await wait(dwell);
}

const shots = [
  ["中控", "总览", "01-overview"],
  ["站点", "网站", "02-sites"],
  ["数据与文件", "文件", "03-files"],
  ["数据与文件", "数据库", "04-databases"],
  ["部署与编排", "Docker 管理", "05-docker"],
  ["安全", "WAF 防火墙", "06-waf"],
  ["安全", "用户管理", "07-users"],
  ["运维", "系统设置", "08-settings"],
];
for (const [g, l, name] of shots) {
  try { await nav(g, l); await page.screenshot({ path: `${OUT}/${name}.png` }); console.log(`[shot] ${name} ok`); }
  catch (e) { console.log(`[shot] ${name} FAIL ${e.message.split("\n")[0]}`); }
}
await browser.close();
console.log("DONE");
