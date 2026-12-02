// UI 界面操作全程录屏：真浏览器驱动面板，从首次初始化到逐页走查，一镜到底。
// 产物：webm-out/*.webm（工作流转 MP4 后随 artifact 上传）。
import { chromium } from "playwright";
import fs from "node:fs";

const BASE = process.env.PANEL_URL || "http://localhost:5241";
const OUT = "webm-out";
fs.mkdirSync(OUT, { recursive: true });

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

const browser = await chromium.launch();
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
await page.getByLabel("管理员用户名").fill("admin");
await wait(400);
await page.getByLabel("密码").fill("UiLive!2345");
await wait(600);
await page.getByRole("button", { name: "创建并登录" }).click();
// 等待进入主界面（侧栏菜单出现）
await page.getByRole("menuitem").first().waitFor({ timeout: 30000 });
await wait(2000);

// ---- 2. 逐组展开侧栏、逐页点击走查（一镜到底）----
const tour = [
  ["中控", ["总览", "多机中控", "终端", "监控告警"]],
  ["站点", ["网站", "SSL 证书"]],
  ["数据与文件", ["数据库", "文件", "备份还原", "计划任务"]],
  ["部署与编排", ["Docker 管理", "运行时"]],
  ["安全", ["WAF 防火墙", "用户管理", "权限与审计"]],
  ["运维", ["告警推送", "系统设置"]],
];

for (const [group, items] of tour) {
  await page.getByRole("menuitem", { name: group }).click();
  await wait(700);
  for (const label of items) {
    await page.getByRole("menuitem", { name: label, exact: true }).click();
    await wait(2200);
  }
}

// ---- 3. 终端页真敲一条命令（xterm 实弹）----
try {
  await page.getByRole("menuitem", { name: "中控" }).click();
  await wait(600);
  await page.getByRole("menuitem", { name: "终端", exact: true }).click();
  await wait(2500);
  await page.keyboard.type("uname -a && date", { delay: 60 });
  await page.keyboard.press("Enter");
  await wait(3000);
} catch (e) {
  console.log("terminal typing skipped:", String(e).slice(0, 200));
}

// ---- 4. 收尾：回到总览停两秒，结束录制 ----
await page.getByRole("menuitem", { name: "总览", exact: true }).click().catch(() => {});
await wait(2000);

await ctx.close(); // 触发视频落盘
await browser.close();
console.log("UI recording done:", fs.readdirSync(OUT).join(", "));
