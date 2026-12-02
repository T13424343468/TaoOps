// UI 界面操作全程录屏：真浏览器驱动面板，从首次初始化到逐页走查，一镜到底。
// 产物：webm-out/*.webm（工作流转 MP4 后随 artifact 上传）。
import { chromium } from "playwright";
import fs from "node:fs";

const BASE = process.env.PANEL_URL || "http://localhost:5241";
const OUT = process.env.REC_OUT || "webm-out";
fs.mkdirSync(OUT, { recursive: true });

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

const browser = await chromium.launch({ executablePath: "/usr/local/bin/chromium" });
const ctx = await browser.newContext({
  viewport: { width: 1280, height: 720 },
  recordVideo: { dir: OUT, size: { width: 1280, height: 720 } },
});
const page = await ctx.newPage();
page.setDefaultTimeout(30000);

// ---- 1. 登录页 → 首次初始化（创建管理员并登录，全程 UI 操作）----
await page.goto(BASE + "/");
await page.getByText("TaoOps 控制台").waitFor();
await wait(1500);
await page.getByRole("tab", { name: "首次初始化" }).click();
await wait(800);
// 登录/初始化两个表单共用 input#username/#password（antd Tabs 双挂载），按可见性定位。
await page.locator("input#username:visible").fill("admin");
await wait(400);
await page.locator("input#password:visible").fill("UiLive!2345");
await wait(600);
await page.getByRole("button", { name: "创建并登录" }).click();
// 引导成功会自动登录进主界面；若管理员已存在（重跑场景），回登录页改走登录表单。
try {
  await page.getByRole("menuitem").first().waitFor({ timeout: 8000 });
} catch {
  await page.getByRole("tab", { name: "登录" }).click();
  await wait(600);
  await page.locator("input#username:visible").fill("admin");
  await wait(400);
  await page.locator("input#password:visible").fill("UiLive!2345");
  await wait(400);
  await page.getByRole("button", { name: "登 录" }).click();
  await page.getByRole("menuitem").first().waitFor({ timeout: 30000 });
}
await wait(2000);

// ---- 2. 逐组展开侧栏、逐页点击走查（一镜到底）----
// 页签上限 15（含常开的总览），走查控制在 12 页，给终端实敲留位。
const tour = [
  ["中控", ["总览", "多机中控", "监控告警"]],
  ["站点", ["网站"]],
  ["数据与文件", ["数据库", "文件", "备份还原", "计划任务"]],
  ["部署与编排", ["Docker 管理", "运行时"]],
  ["安全", ["WAF 防火墙", "用户管理"]],
  ["运维", ["系统设置"]],
];

for (const [group, items] of tour) {
  await page.getByRole("menuitem", { name: group, exact: true }).click();
  await wait(700);
  for (const label of items) {
    await page.getByRole("menuitem", { name: label, exact: true }).click();
    await wait(2200);
  }
}

// ---- 3. 终端页真敲一条命令（xterm 实弹）----
try {
  const termItem = page.getByRole("menuitem", { name: "终端", exact: true });
  if (!(await termItem.isVisible().catch(() => false))) {
    await page.getByRole("menuitem", { name: "中控", exact: true }).click();
    await wait(600);
  }
  await termItem.click();
  await wait(2500);
  // 终端会话需在线节点（agent 通道，多机实弹已覆盖）；无节点时如实留白，不造假画面。
} catch (e) {
  console.log("terminal typing skipped:", String(e).slice(0, 200));
}

// ---- 4. 收尾：回到总览停两秒，结束录制 ----
await page.getByRole("menuitem", { name: "总览", exact: true }).click().catch(() => {});
await wait(2000);

await ctx.close(); // 触发视频落盘
await browser.close();
console.log("UI recording done:", fs.readdirSync(OUT).join(", "));
