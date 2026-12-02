// 全量界面实弹录屏：33 页全走查，可实弹功能全操作（真节点、真 CRUD、真下发）。
// 前置：面板 TLS 模式运行；被控端 agent 已接入（节点在线）。
// 产物：webm-out/*.webm（工作流转 MP4 后随 artifact 上传）。
import { chromium } from "playwright";
import fs from "node:fs";

const BASE = process.env.PANEL_URL || "https://localhost:5241";
const OUT = process.env.REC_OUT || "webm-out";
fs.mkdirSync(OUT, { recursive: true });

const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const step = (t) => console.log(`[rec] ${t}`);

const browser = await chromium.launch(process.env.CHROME_PATH ? { executablePath: process.env.CHROME_PATH } : {});
const ctx = await browser.newContext({
  viewport: { width: 1280, height: 720 },
  ignoreHTTPSErrors: true,
  recordVideo: { dir: OUT, size: { width: 1280, height: 720 } },
});
const page = await ctx.newPage();
page.setDefaultTimeout(20000);

// ---------- 通用动作 ----------
async function closeTab(label) {
  const x = page.locator(`[role=button][aria-label="关闭 ${label}"]`);
  if (await x.isVisible().catch(() => false)) { await x.click(); await wait(400); }
}

async function nav(group, label, dwell = 2200) {
  const item = page.getByRole("menuitem", { name: label, exact: true });
  if (!(await item.isVisible().catch(() => false))) {
    await page.getByRole("menuitem", { name: group, exact: true }).click();
    await wait(700);
  }
  await item.click();
  await wait(dwell);
}

// 选节点：点开第一个「选择节点」下拉，选第一项（hostname）。
async function pickNode() {
  const sel = page.locator(".ant-select:has(.ant-select-selection-placeholder)").first();
  if (!(await sel.isVisible().catch(() => false))) return false;
  await sel.click();
  await wait(600);
  const opt = page.locator(".ant-select-item-option").first();
  if (!(await opt.isVisible().catch(() => false))) return false;
  await opt.click();
  await wait(1200);
  return true;
}

async function fillForm(fields) {
  for (const [sel, val] of fields) {
    const loc = sel.startsWith("textarea") ? page.locator(sel) : page.locator(sel);
    await loc.first().fill(val);
    await wait(350);
  }
}

async function submitModal(buttonText, successText, timeout = 30000) {
  await page.getByRole("button", { name: buttonText }).last().click();
  if (successText) {
    await page.getByText(successText).first().waitFor({ timeout }).catch(() => {
      step(`WARN: 未捕获成功提示「${successText}」（如实呈现实际结果）`);
    });
  }
  await wait(1200);
}

async function confirmPop() {
  const btn = page.locator(".ant-popconfirm .ant-btn-primary, .ant-popover .ant-btn-primary").first();
  await btn.click({ timeout: 5000 }).catch(() => step("WARN: 确认气泡未出现（可能无需确认）"));
  await wait(1200);
}

async function modalOk() {
  const btn = page.locator(".ant-modal .ant-btn-primary").last();
  await btn.click({ timeout: 5000 }).catch(() => step("WARN: 弹窗确认按钮未找到"));
  await wait(1800);
  // 操作失败时弹窗可能保持打开：按 Escape 收起，避免遮挡后续点击（实际结果如实录进画面）。
  if (await page.locator(".ant-modal:visible").first().isVisible().catch(() => false)) {
    await page.keyboard.press("Escape");
    await wait(600);
  }
}

// ---------- 0. 登录（首次初始化 / 重跑走登录） ----------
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

// ---------- 1. 总览：主题设置实弹保存 ----------
step("总览：主题设置");
{
  await page.getByRole("button", { name: "主题设置" }).click();
  await wait(800);
  const save = page.getByRole("button", { name: "保 存" }).first();
  if (await save.isVisible().catch(() => false)) { await save.click(); await wait(1200); }
  await page.keyboard.press("Escape");
  await wait(600);
}

// ---------- 2. 多机中控：批量下发实弹 ----------
step("多机中控：批量下发");
await nav("中控", "多机中控");
{
  await pickNode();
  const row = page.locator(".ant-table-row").first();
  if (await row.isVisible().catch(() => false)) {
    await row.locator("input[type=checkbox], .ant-checkbox-input").first().click().catch(() => {});
    await wait(500);
    const run = page.getByRole("button", { name: /执行/ }).first();
    if (await run.isEnabled().catch(() => false)) { await run.click(); await wait(2500); }
  }
  await wait(1500);
}
await closeTab("多机中控");

// ---------- 3. 终端：真连接真敲命令 ----------
step("终端：实弹命令");
await nav("中控", "终端");
{
  await pickNode();
  await page.getByRole("button", { name: "连接节点" }).click();
  await wait(2000);
  const input = page.locator('input[placeholder*="输入命令"]');
  if (await input.isVisible().catch(() => false)) {
    for (const cmd of ["uname -a", "uptime", "mkdir -p /tmp/taoops-live && echo taoops-live-fire > /tmp/taoops-live/hello.txt", "ls -la /tmp/taoops-live"]) {
      await input.fill(cmd);
      await wait(500);
      await input.press("Enter");
      await wait(2200);
    }
  }
}
await closeTab("终端");

// ---------- 4. 监控告警：真节点指标 ----------
step("监控告警");
await nav("中控", "监控告警", 3000);
await wait(2000);
await closeTab("监控告警");

// ---------- 5. 网站：新增站点实弹（内联卡片，确认提交） ----------
step("网站：新增站点");
await nav("站点", "网站");
{
  await pickNode();
  await page.getByRole("button", { name: "新增站点" }).click();
  await wait(800);
  await fillForm([["input#name", "live-fire"], ["input#domains", "livefire.local"], ["input#proxy", "http://127.0.0.1:8080"]]);
  await page.getByRole("button", { name: "确认提交" }).click();
  await wait(2500);
  await page.getByRole("button", { name: /取\s*消/ }).click().catch(() => {});
  await wait(500);
}
await closeTab("网站");

// ---------- 6. 网站统计 ----------
step("网站统计");
await nav("站点", "网站统计", 2500);
await pickNode();
await wait(1500);
await closeTab("网站统计");

// ---------- 7. SSL 证书：自签实弹 ----------
step("SSL：自签证书");
await nav("站点", "SSL 证书");
{
  await pickNode();
  await page.locator('.ant-card:has-text("自签证书") input[placeholder="域名"]').fill("livefire.local");
  await wait(300);
  await page.locator('.ant-card:has-text("自签证书") input[placeholder="有效天数"]').fill("365");
  await wait(300);
  await page.locator('.ant-card:has-text("自签证书")').getByRole("button", { name: /生\s*成/ }).click();
  await page.getByText("自签证书已生成").first().waitFor({ timeout: 30000 }).catch(() => step("WARN: 自签提示未捕获"));
  await wait(1500);
}
await closeTab("SSL 证书");

// ---------- 8. 负载均衡：添加后端实弹 ----------
step("负载均衡：添加后端");
await nav("站点", "负载均衡");
{
  await pickNode();
  await fillForm([['input[placeholder*="上游组名"]', "web-pool"], ['input[placeholder*="后端地址"]', "127.0.0.1"], ['input[placeholder="端口"]', "8080"]]);
  await page.getByRole("button", { name: /添\s*加/ }).last().click();
  await wait(2500);
}
await closeTab("负载均衡");

// ---------- 9. 邮局：DKIM 生成 + 邮箱账号实弹 ----------
step("邮局");
await nav("站点", "邮局");
{
  await pickNode();
  await page.getByRole("button", { name: "生成 DKIM 密钥" }).click();
  await wait(800);
  await page.locator('.ant-modal:has-text("生成 DKIM 密钥") input#domain').fill("livefire.local");
  await wait(300);
  await modalOk(); // 弹窗 okText「生成」
  await wait(1500);
  await page.keyboard.press("Escape"); // 关闭 DKIM/SPF/DMARC 记录展示弹窗
  await wait(800);
  await page.getByRole("button", { name: "新增邮箱账号" }).click();
  await wait(800);
  await fillForm([['.ant-modal:has-text("新增邮箱账号") input#user', "live"], ['.ant-modal:has-text("新增邮箱账号") input#domain', "livefire.local"], ['.ant-modal:has-text("新增邮箱账号") input#password', "LiveMail!2345"]]);
  await modalOk(); // okText「创建」
}
await closeTab("邮局");

// ---------- 10. 数据库：状态查询实弹 ----------
step("数据库：状态查询");
await nav("数据与文件", "数据库");
{
  await pickNode();
  await page.getByRole("button", { name: "查询状态" }).click();
  await wait(3000);
}
await closeTab("数据库");

// ---------- 11. 主从复制 ----------
step("主从复制");
await nav("数据与文件", "主从复制", 2500);
await pickNode();
await wait(1500);
await closeTab("主从复制");

// ---------- 12. 文件：上传/编辑/分享/回收站全链路实弹 ----------
step("文件：全链路实弹");
await nav("数据与文件", "文件");
{
  await pickNode();
  const dirInput = page.locator('input[placeholder*="目录"]');
  if (await dirInput.isVisible().catch(() => false)) {
    await dirInput.fill("/tmp/taoops-live");
    await page.getByRole("button", { name: "刷 新" }).click();
    await wait(2000);
  }
  // 上传真文件
  const fileInput = page.locator('input[type="file"]').first();
  fs.writeFileSync("/tmp/upload-live.txt", "TaoOps 界面实弹录屏上传文件\n");
  await fileInput.setInputFiles("/tmp/upload-live.txt").catch(() => step("WARN: 上传输入框未找到"));
  await wait(3000);
  // 在线编辑：点文件名链接打开编辑抽屉
  const fileLink = page.locator('a', { hasText: /^hello\.txt$/ }).first();
  if (await fileLink.isVisible().catch(() => false)) {
    await fileLink.click();
    await wait(1800);
    const ta = page.locator(".ant-drawer textarea").last();
    if (await ta.isVisible().catch(() => false)) {
      await ta.fill("edited-by-ui-recording");
      await wait(400);
      await page.locator(".ant-drawer:visible").last().getByRole("button", { name: /保\s*存/ }).click();
      await wait(600);
      await confirmPop(); // 「确认保存？原文件会自动备份」
      await wait(1500);
      await page.locator(".ant-drawer:visible").last().getByRole("button", { name: /取\s*消/ }).click().catch(() => {});
      await wait(800);
      if (await page.locator(".ant-drawer:visible").first().isVisible().catch(() => false)) {
        await page.keyboard.press("Escape");
        await wait(600);
      }
    }
  }
  // 行内外链分享（精确匹配行内「分 享」，避免命中工具栏「外链分享」）
  const shareBtn = page.getByRole("button", { name: "分 享", exact: true }).first();
  if (await shareBtn.isVisible().catch(() => false)) {
    await shareBtn.click();
    await wait(2000);
  }
  // 行内删除 → 回收站 → 恢复
  const delBtn = page.getByRole("button", { name: /删\s*除/ }).first();
  if (await delBtn.isVisible().catch(() => false)) {
    await delBtn.click();
    await wait(600);
    await confirmPop();
    await wait(1500);
    const trashBtn = page.getByRole("button", { name: "回收站" }).first();
    if (await trashBtn.isVisible().catch(() => false)) {
      await trashBtn.click();
      await wait(2000);
      const restore = page.getByRole("button", { name: /恢\s*复/ }).first();
      if (await restore.isVisible().catch(() => false)) { await restore.click(); await wait(1500); }
      await page.keyboard.press("Escape");
      await wait(500);
    }
  }
  await wait(1000);
}
await closeTab("文件");

// ---------- 13. FTP：账号创建实弹（内联卡片，确认提交） ----------
step("FTP：创建账号");
await nav("数据与文件", "FTP");
{
  await pickNode();
  await page.getByRole("button", { name: "新增账号" }).click().catch(() => step("WARN: FTP 新增入口未找到"));
  await wait(800);
  await fillForm([["input#user", "liveftp"], ["input#password", "LiveFtp!2345"], ["input#root", "/tmp/taoops-live"]]);
  await page.getByRole("button", { name: "确认提交" }).click();
  await wait(2500);
  await page.getByRole("button", { name: /取\s*消/ }).click().catch(() => {});
  await wait(500);
}
await closeTab("FTP");

// ---------- 14. 备份还原：策略 + 立即执行实弹 ----------
step("备份还原：策略实弹");
await nav("数据与文件", "备份还原");
{
  await pickNode();
  await fillForm([["input#name", "live-policy"], ["input#source", "/tmp/taoops-live"], ["input#schedule", "interval:3600"]]);
  await page.locator('button[type="submit"]').last().click(); // 表单内「添加策略」
  await wait(2500);
  const runBtn = page.getByRole("button", { name: "立即执行" }).first();
  if (await runBtn.isVisible().catch(() => false)) {
    await runBtn.click();
    await wait(600);
    await confirmPop();
    await wait(3000);
  }
}
await closeTab("备份还原");

// ---------- 15. 计划任务：新增/触发/删除实弹 ----------
step("计划任务：实弹");
await nav("数据与文件", "计划任务");
{
  await pickNode();
  await page.getByRole("button", { name: "新增任务" }).click();
  await wait(800);
  await fillForm([["input#name", "live-echo"], ["input#schedule", "* * * * *"], ["input#command", "echo live-fire >> /tmp/taoops-live/cron.log"]]);
  await page.getByRole("button", { name: "确认添加" }).click();
  await wait(2500);
  const trig = page.getByRole("button", { name: "立即执行" }).first();
  if (await trig.isVisible().catch(() => false)) {
    await trig.click();
    await wait(2500);
  }
  const del = page.getByRole("button", { name: /删\s*除/ }).first();
  if (await del.isVisible().catch(() => false)) {
    await del.click();
    await wait(600);
    await confirmPop();
    await wait(1500);
  }
}
await closeTab("计划任务");

// ---------- 16. 应用部署 ----------
step("应用部署");
await nav("部署与编排", "应用部署", 2500);
await pickNode();
await wait(1500);
await closeTab("应用部署");

// ---------- 17. Docker 管理（无守护进程时如实呈现） ----------
step("Docker 管理");
await nav("部署与编排", "Docker 管理", 2500);
await pickNode();
await wait(2000);
await closeTab("Docker 管理");

// ---------- 18. K8s 集群：接入弹窗走查 ----------
step("K8s 集群");
await nav("部署与编排", "K8s 集群", 2500);
{
  await page.getByRole("button", { name: "接入集群" }).click();
  await wait(1000);
  await page.keyboard.press("Escape");
  await wait(500);
}
await closeTab("K8s 集群");

// ---------- 19. 运行时：项目创建/启动/停止实弹 ----------
step("运行时：项目实弹");
await nav("部署与编排", "运行时");
{
  await pickNode();
  await page.getByRole("button", { name: "新建项目" }).click();
  await wait(800);
  await fillForm([["input#id", "live-web"], ["input#name", "实弹演示"], ["input#start_cmd", "sleep,3600"], ["input#work_dir", "/tmp/taoops-live"]]);
  // 运行时类型下拉
  const kindSel = page.locator(".ant-modal .ant-select").first();
  if (await kindSel.isVisible().catch(() => false)) {
    await kindSel.click();
    await wait(600);
    await page.locator(".ant-select-item-option").first().click();
    await wait(500);
  }
  await submitModal(/确\s*定|创\s*建/, null);
  await wait(2000);
  const start = page.getByRole("button", { name: /启\s*动/ }).first();
  if (await start.isVisible().catch(() => false)) { await start.click(); await wait(600); await confirmPop(); await wait(2000); }
  const stop = page.getByRole("button", { name: /停\s*止/ }).first();
  if (await stop.isVisible().catch(() => false)) { await stop.click(); await wait(600); await confirmPop(); await wait(2000); }
  const del = page.getByRole("button", { name: /删\s*除/ }).first();
  if (await del.isVisible().catch(() => false)) { await del.click(); await wait(600); await confirmPop(); await wait(1500); }
}
await closeTab("运行时");

// ---------- 20. 环境变量：探测实弹 ----------
step("环境变量：探测");
await nav("部署与编排", "环境变量");
{
  await pickNode();
  await page.getByRole("button", { name: "探 测" }).click().catch(() => {});
  await wait(3000);
}
await closeTab("环境变量");

// ---------- 21. 一键迁移（需双节点，如实呈现） ----------
step("一键迁移");
await nav("部署与编排", "一键迁移", 2500);
await pickNode();
await wait(1500);
await closeTab("一键迁移");

// ---------- 22. WAF：规则新增/热加载/删除实弹 ----------
step("WAF：规则实弹");
await nav("安全", "WAF 防火墙");
{
  await pickNode();
  await page.getByRole("button", { name: "新增规则" }).click();
  await wait(800);
  await fillForm([["input#name", "live-block-scan"], ["input#pattern", "livefire-scan"]]);
  const cat = page.locator(".ant-modal .ant-select").first();
  if (await cat.isVisible().catch(() => false)) {
    await cat.click();
    await wait(600);
    await page.locator(".ant-select-item-option").first().click();
    await wait(500);
  }
  await submitModal(/确\s*定|保\s*存/, null);
  await wait(1500);
  await page.getByRole("button", { name: "预览生成配置" }).click().catch(() => {});
  await wait(2000);
  await page.keyboard.press("Escape");
  await wait(500);
  const del = page.getByRole("button", { name: /删\s*除/ }).first();
  if (await del.isVisible().catch(() => false)) { await del.click(); await wait(600); await confirmPop(); await wait(1500); }
}
await closeTab("WAF 防火墙");

// ---------- 23. GEO：规则 JSON 保存热加载实弹 ----------
step("GEO：规则实弹");
await nav("安全", "GEO 地区限制");
{
  await pickNode();
  const ta = page.locator("textarea").first();
  if (await ta.isVisible().catch(() => false)) {
    await ta.fill('{"allow":[],"deny":["7.7.7.0/24"]}');
    await wait(400);
    await page.getByRole("button", { name: "保存并热加载" }).first().click();
    await wait(2500);
  }
}
await closeTab("GEO 地区限制");

// ---------- 24. 主机防火墙：规则下发实弹 ----------
step("主机防火墙：下发");
await nav("安全", "主机防火墙");
{
  await pickNode();
  await page.locator('input#port').fill("8765");
  await wait(300);
  const opSel = page.locator(".ant-select:has(input#op)").first();
  if (await opSel.isVisible().catch(() => false)) {
    await opSel.click();
    await wait(600);
    await page.locator(".ant-select-item-option").first().click().catch(() => {});
    await wait(400);
  }
  const protoSel = page.locator(".ant-select:has(input#proto)").first();
  if (await protoSel.isVisible().catch(() => false)) {
    await protoSel.click();
    await wait(600);
    await page.locator(".ant-select-item-option").first().click().catch(() => {});
    await wait(400);
  }
  await page.getByRole("button", { name: "下 发" }).click();
  await wait(3000);
}
await closeTab("主机防火墙");

// ---------- 25. 用户管理：创建/删除实弹 ----------
step("用户管理：实弹");
await nav("安全", "用户管理");
{
  await page.getByRole("button", { name: /新增用户/ }).click();
  await wait(800);
  await fillForm([["input#username", "recorder"], ["input#password", "RecUser!2345"]]);
  const role = page.locator(".ant-modal .ant-select").first();
  if (await role.isVisible().catch(() => false)) {
    await role.click();
    await wait(600);
    await page.locator(".ant-select-item-option").first().click();
    await wait(500);
  }
  await submitModal(/确\s*定|创\s*建/, null);
  await wait(1500);
  const del = page.getByRole("button", { name: /删\s*除/ }).last();
  if (await del.isVisible().catch(() => false)) { await del.click(); await wait(600); await confirmPop(); await wait(1500); }
}
await closeTab("用户管理");

// ---------- 26. 权限与审计：校验 + 导出 ----------
step("权限与审计");
await nav("安全", "权限与审计", 2500);
{
  await page.getByRole("button", { name: "重新校验" }).click().catch(() => {});
  await wait(2500);
  await page.getByRole("button", { name: "导出 CSV" }).click().catch(() => {});
  await wait(1500);
}
await closeTab("权限与审计");

// ---------- 27. 两步验证：生成密钥（不完成绑定，避免锁定） ----------
step("两步验证：生成密钥");
await nav("安全", "两步验证", 2500);
{
  const pwd = page.locator('input[type="password"]').first();
  if (await pwd.isVisible().catch(() => false)) {
    await pwd.fill("UiLive!2345");
    await page.getByRole("button", { name: "生成密钥" }).click();
    await wait(3000);
  }
}
await closeTab("两步验证");

// ---------- 28. AI 运维：深度分析 ----------
step("AI 运维");
await nav("运维", "AI 运维", 2500);
{
  await pickNode();
  await page.getByRole("button", { name: "深度分析" }).click().catch(() => {});
  await wait(3000);
}
await closeTab("AI 运维");

// ---------- 29. 升级与规则包：打包实弹 ----------
step("升级与规则包：打包");
await nav("运维", "升级与规则包");
{
  await pickNode();
  const src = page.locator('input[placeholder*="源路径"], input[placeholder*="应用目录"]').first();
  if (await src.isVisible().catch(() => false)) {
    await src.fill("/tmp/taoops-live");
    await wait(300);
    await page.getByRole("button", { name: /预\s*检/ }).click().catch(() => {});
    await wait(2500);
    await page.getByRole("button", { name: /打\s*包/ }).click().catch(() => {});
    await wait(3000);
  }
}
await closeTab("升级与规则包");

// ---------- 30. 告警推送：渠道新增/删除实弹 ----------
step("告警推送：渠道实弹");
await nav("运维", "告警推送");
{
  await fillForm([["input#name", "live-hook"], ["input#url", "https://hooks.example.com/live-fire"]]);
  await page.getByRole("button", { name: "添加渠道" }).click();
  await wait(2500);
  const del = page.getByRole("button", { name: /删\s*除|停\s*用/ }).last();
  if (await del.isVisible().catch(() => false)) { await del.click(); await wait(600); await confirmPop(); await wait(1500); }
}
await closeTab("告警推送");

// ---------- 31. 日志清理：策略实弹 ----------
step("日志清理：策略实弹");
await nav("运维", "日志清理");
{
  await pickNode();
  const pathInput = page.locator('input#path, input[placeholder*="路径"]').first();
  if (await pathInput.isVisible().catch(() => false)) {
    await pathInput.fill("/tmp/taoops-live");
    await wait(300);
    await page.getByRole("button", { name: /添\s*加/ }).last().click();
    await wait(2500);
  }
}
await closeTab("日志清理");

// ---------- 32. 系统设置：阈值保存实弹 ----------
step("系统设置：阈值保存");
await nav("运维", "系统设置", 2500);
{
  const nums = page.locator(".ant-input-number input");
  const n = await nums.count();
  for (let i = 0; i < n; i++) {
    await nums.nth(i).fill("85");
    await wait(300);
  }
  await page.getByRole("button", { name: /保\s*存/ }).click();
  await page.getByText("告警阈值已保存").first().waitFor({ timeout: 15000 }).catch(() => step("WARN: 阈值保存提示未捕获"));
  await wait(1500);
}
await closeTab("系统设置");

// ---------- 33. 回总览收尾 ----------
step("收尾");
await page.getByRole("menuitem", { name: "总览", exact: true }).click().catch(() => {});
await wait(2500);

await ctx.close();
await browser.close();
console.log("FULL UI recording done:", fs.readdirSync(OUT).join(", "));
