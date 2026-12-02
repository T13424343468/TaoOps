// 全状态界面实弹录屏：所有页面 × 所有状态（老板令 2026-12-03）。
// 三段一镜：①空态（无节点，33 页逐页空态呈现）→ ②报错态（真实错误触发：
// 表单校验、失败命令、无服务页真实报错）→ ③有数据态（被控端真实接入，
// 节点在线、真实采样、真实 CRUD 落盘）。
// 前置：面板 TLS 模式运行；AGENT_BIN 指向被控端二进制（脚本内负责启动）。
import { chromium } from "playwright";
import fs from "node:fs";
import { spawn } from "node:child_process";

const BASE = process.env.PANEL_URL || "https://localhost:5241";
const OUT = process.env.REC_OUT || "webm-out";
const AGENT_BIN = process.env.AGENT_BIN || "";
const AGENT_DATA = process.env.AGENT_DATA || "/tmp/taoops-agent-states";
fs.mkdirSync(OUT, { recursive: true });

const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const step = (t) => console.log(`[states] ${t}`);

const browser = await chromium.launch(process.env.CHROME_PATH ? { executablePath: process.env.CHROME_PATH } : {});
const ctx = await browser.newContext({
  viewport: { width: 1280, height: 720 },
  ignoreHTTPSErrors: true,
  recordVideo: { dir: OUT, size: { width: 1280, height: 720 } },
});
const page = await ctx.newPage();
page.setDefaultTimeout(20000);

async function closeTab(label) {
  const x = page.locator(`[role=button][aria-label="关闭 ${label}"]`);
  if (await x.isVisible().catch(() => false)) { await x.click(); await wait(400); }
}

async function nav(group, label, dwell = 1800) {
  const item = page.getByRole("menuitem", { name: label, exact: true });
  if (!(await item.isVisible().catch(() => false))) {
    // 侧栏底部收起按钮可能遮挡组头：DOM 直点绕过命中测试。
    await page.getByRole("menuitem", { name: group, exact: true }).evaluate((el) => el.click());
    await wait(700);
  }
  await item.evaluate((el) => el.click()).catch(async () => {
    await item.click({ force: true });
  });
  await wait(dwell);
}

// ---------- 登录（首次初始化 / 重跑走登录） ----------
step("登录");
await page.goto(BASE + "/");
await page.getByText("TaoOps 控制台").waitFor();
await wait(1500);
await page.getByRole("tab", { name: "首次初始化" }).click();
await wait(800);
await page.locator("input#username:visible").fill("admin");
await wait(400);
await page.locator("input#password:visible").fill("UiLive!2345");
await wait(600);
await page.getByRole("button", { name: "创建并登录" }).click();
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

// ---------- 阶段一：空态（无节点，33 页逐页） ----------
const PAGES = [
  ["中控", "总览"], ["中控", "多机中控"], ["中控", "终端"], ["中控", "监控告警"],
  ["站点", "网站"], ["站点", "网站统计"], ["站点", "SSL 证书"], ["站点", "负载均衡"], ["站点", "邮局"],
  ["数据与文件", "数据库"], ["数据与文件", "主从复制"], ["数据与文件", "文件"], ["数据与文件", "FTP"], ["数据与文件", "备份还原"], ["数据与文件", "计划任务"],
  ["部署与编排", "应用部署"], ["部署与编排", "Docker 管理"], ["部署与编排", "K8s 集群"], ["部署与编排", "运行时"], ["部署与编排", "环境变量"], ["部署与编排", "一键迁移"],
  ["安全", "WAF 防火墙"], ["安全", "GEO 地区限制"], ["安全", "主机防火墙"], ["安全", "用户管理"], ["安全", "权限与审计"], ["安全", "两步验证"],
  ["运维", "AI 运维"], ["运维", "升级与规则包"], ["运维", "告警推送"], ["运维", "日志清理"], ["运维", "系统设置"],
];
step("阶段一：空态全走查（无节点）");
for (const [g, label] of PAGES) {
  await nav(g, label);
  await closeTab(label);
}
await wait(1000);

// ---------- 阶段二：报错态（真实错误触发） ----------
step("阶段二：报错态");
// 2.1 终端：真实失败命令（错误输出如实呈现）
await nav("中控", "终端", 2500);
{
  const connect = page.getByRole("button", { name: "连接节点" }).first();
  if (await connect.isVisible().catch(() => false)) {
    await connect.click().catch(() => {});
    await wait(1500);
  }
  // 无节点时终端如实呈现未连接态；敲一条必然失败的命令看错误回显。
  await page.keyboard.type("cat /nonexistent-taoops-demo && echo SHOULD-NOT-SEE-THIS\n").catch(() => {});
  await wait(2000);
  await page.keyboard.type("exit\n").catch(() => {});
  await wait(1200);
}
await closeTab("终端");

// 2.2 网站：空表单提交 → 校验错误
await nav("站点", "网站", 2200);
{
  const add = page.getByRole("button", { name: /添加|新建|创建/ }).first();
  if (await add.isVisible().catch(() => false)) {
    await add.click();
    await wait(1000);
    await page.locator(".ant-modal .ant-btn-primary").last().click().catch(() => {});
    await wait(1500); // 校验错误红字如实呈现
    await page.keyboard.press("Escape");
    await wait(600);
  }
}
await closeTab("网站");

// 2.3 数据库 / K8s / 邮局：无服务环境的真实报错
for (const [g, label] of [["数据与文件", "数据库"], ["部署与编排", "K8s 集群"], ["站点", "邮局"]]) {
  await nav(g, label, 2600);
  await closeTab(label);
}

// 2.4 文件：进入不存在目录 → 真实报错
await nav("数据与文件", "文件", 2200);
{
  const sel = page.locator(".ant-select:has(.ant-select-selection-placeholder)").first();
  if (await sel.isVisible().catch(() => false)) {
    await sel.click(); await wait(600);
    await page.locator(".ant-select-item-option").first().click().catch(() => {});
    await wait(1500);
  }
  const pathInput = page.locator("input[placeholder*='路径'], input[placeholder*='目录']").first();
  if (await pathInput.isVisible().catch(() => false)) {
    await pathInput.fill("/nonexistent-taoops-demo");
    await pathInput.press("Enter");
    await wait(2000); // 报错提示如实呈现
  }
}
await closeTab("文件");
await wait(1000);

// ---------- 阶段三：有数据态（被控端真实接入） ----------
step("阶段三：被控端接入");
if (!AGENT_BIN) {
  console.error("AGENT_BIN not set; skip phase 3");
} else {
  const agent = spawn(AGENT_BIN, [], {
    env: {
      ...process.env,
      TAOOPS_SERVER: "localhost:5241",
      TAOOPS_AGENT_ID: "rec-states-01",
      TAOOPS_DATA_DIR: AGENT_DATA,
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  agent.stdout.on("data", (d) => process.stdout.write(`[agent] ${d}`));
  agent.stderr.on("data", (d) => process.stderr.write(`[agent!] ${d}`));
  step("等待节点上线");
  await wait(12000);

  // 多机中控：展开在线节点下拉留证，选真实节点执行批量下发
  await nav("中控", "多机中控", 3000);
  {
    const sel = page.locator(".ant-select:has(.ant-select-selection-placeholder)").first();
    if (await sel.isVisible().catch(() => false)) {
      await sel.click(); await wait(1000); // 下拉展开，选项清单如实入镜
      const opt = page.locator(".ant-select-item-option").first();
      if (await opt.isVisible().catch(() => false)) {
        await opt.click(); await wait(800);
        const run = page.getByRole("button", { name: /执行/ }).first();
        if (await run.isVisible().catch(() => false)) {
          await run.click(); await wait(5000); // 批量下发真实执行，结果入镜
        }
      } else {
        await wait(2000); // 下拉为空也如实录下
        await page.keyboard.press("Escape");
      }
      await wait(500);
    }
  }
  await closeTab("多机中控");

  // 总览：节点总数/在线/健康表真实数据
  await nav("中控", "总览", 3000);
  await closeTab("总览");

  // 监控告警：选节点看真实采样曲线
  await nav("中控", "监控告警", 2500);
  {
    const sel = page.locator(".ant-select:has(.ant-select-selection-placeholder)").first();
    if (await sel.isVisible().catch(() => false)) {
      await sel.click(); await wait(600);
      await page.locator(".ant-select-item-option").first().click().catch(() => {});
      await wait(3500); // 曲线渲染
    }
  }
  await closeTab("监控告警");

  // 文件：真实建目录
  await nav("数据与文件", "文件", 2500);
  {
    const sel = page.locator(".ant-select:has(.ant-select-selection-placeholder)").first();
    if (await sel.isVisible().catch(() => false)) {
      await sel.click(); await wait(600);
      await page.locator(".ant-select-item-option").first().click().catch(() => {});
      await wait(1500);
    }
    const mk = page.getByRole("button", { name: /新建目录|新建文件夹/ }).first();
    if (await mk.isVisible().catch(() => false)) {
      await mk.click(); await wait(800);
      await page.locator(".ant-modal input:visible").last().fill("states-demo");
      await page.locator(".ant-modal .ant-btn-primary").last().click();
      await wait(1800);
    }
  }
  await closeTab("文件");

  // 计划任务：真实建任务
  await nav("数据与文件", "计划任务", 2500);
  {
    const sel = page.locator(".ant-select:has(.ant-select-selection-placeholder)").first();
    if (await sel.isVisible().catch(() => false)) {
      await sel.click(); await wait(600);
      await page.locator(".ant-select-item-option").first().click().catch(() => {});
      await wait(1500);
    }
    const add = page.getByRole("button", { name: /添加|新建/ }).first();
    if (await add.isVisible().catch(() => false)) {
      await add.click(); await wait(900);
      const inputs = page.locator(".ant-modal input:visible");
      if (await inputs.nth(0).isVisible().catch(() => false)) await inputs.nth(0).fill("states-demo-task");
      await wait(300);
      await page.locator(".ant-modal .ant-btn-primary").last().click();
      await wait(1800);
    }
  }
  await closeTab("计划任务");

  // 终端：真实命令回显（有节点）
  await nav("中控", "终端", 2500);
  {
    const connect = page.getByRole("button", { name: "连接节点" }).first();
    if (await connect.isVisible().catch(() => false)) { await connect.click().catch(() => {}); await wait(2000); }
    await page.keyboard.type("uname -a && uptime\n").catch(() => {});
    await wait(2500);
  }
  await closeTab("终端");
  agent.kill("SIGTERM");
  await wait(1000);
}

step("收尾：回到总览定格");
await nav("中控", "总览", 2500);
await wait(2000);
await ctx.close();
await browser.close();
console.log("[states] ALL PHASES DONE");
