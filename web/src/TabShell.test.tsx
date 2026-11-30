// FR-B12-1 页签壳测试：开/切/关/恢复/上限五类用例（PRD v0.6 验收口径）。
// 刷新恢复覆盖评审补充的两个边界：「关闭全部后刷新」与「恢复后继续开关」。
import { describe, expect, it, vi, beforeAll, beforeEach, afterEach } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useNavigate } from "react-router-dom";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";

import AppShell from "./App";
import type { AuthUser } from "./api/client";

const user: AuthUser = { username: "admin", role: "Admin" };

beforeAll(() => {
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    const u = String(url);
    const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });
    if (u.includes("/api/nodes")) return json([]);
    if (u.includes("/api/audit/verify")) return json({ valid: true, broken_at_seq: null });
    if (u.includes("/api/audit")) return json([]);
    if (u.includes("/api/waf/rules") || u.includes("/api/waf/events")) return json([]);
    if (u.includes("/api/push/")) return json([]);
    if (u.includes("/api/auth/totp/status")) return json({ enabled: false });
    if (u.includes("/api/acme/")) return json([]);
    if (u.includes("/api/k8s/clusters")) return json([]);
    if (u.includes("/api/k8s/")) return json([]);
    if (u.includes("/api/relay/stats")) return json({});
    if (u.includes("/backup/policy")) return json({ exit_code: 0, output: "[]" });
    if (u.includes("/api/env")) return json({ installed: true });
    if (u.includes("/migrate")) return json({ exit_code: 0, output: "precheck ok" });
    if (u.includes("/cron")) return json({ exit_code: 0, output: JSON.stringify({ jobs: [] }) });
    if (u.includes("/site")) return json({ exit_code: 0, output: JSON.stringify({ sites: [] }) });
    if (u.includes("/db/ops")) return json({ exit_code: 0, output: "[]" });
    if (u.includes("/ftp")) return json([]);
    return json([]);
  }));
});

// 导航探针：模拟菜单点击 / hash 直链进入目标路由。
function NavProbe({ to, text }: { to: string; text: string }) {
  const nav = useNavigate();
  return <button onClick={() => nav(to)}>{text}</button>;
}

function renderShell(path = "/dash") {
  return render(
    <ConfigProvider locale={zhCN}>
      <MemoryRouter initialEntries={[path]}>
        <NavProbe to="/audit" text="go-audit" />
        <NavProbe to="/push" text="go-push" />
        <NavProbe to="/term" text="go-term" />
        <NavProbe to="/backup" text="go-backup" />
        <NavProbe to="/logclean" text="go-logclean" />
        <NavProbe to="/db-replica" text="go-dbreplica" />
        <NavProbe to="/ssl" text="go-ssl" />
        <NavProbe to="/totp" text="go-totp" />
        <NavProbe to="/waf" text="go-waf" />
        <NavProbe to="/migrate" text="go-migrate" />
        <NavProbe to="/lb" text="go-lb" />
        <NavProbe to="/k8s" text="go-k8s" />
        <NavProbe to="/env" text="go-env" />
        <NavProbe to="/ftp" text="go-ftp" />
        <NavProbe to="/cron" text="go-cron" />
        <Routes>
          <Route path="*" element={<AppShell user={user} onLogout={() => {}} />} />
        </Routes>
      </MemoryRouter>
    </ConfigProvider>,
  );
}

const tablist = () => screen.getByRole("tablist", { name: "页签栏" });
const tabNames = () => Array.from(tablist().querySelectorAll<HTMLElement>("[role='tab']")).map((el) => (el.textContent ?? "").replace(/×$/, ""));

beforeEach(() => {
  localStorage.clear();
});
afterEach(() => {
  cleanup();
  localStorage.clear();
});

describe("FR-B12-1 页签壳", () => {
  it("开页签：直链进入未开页面自动新开并激活；重复进入不重复开", async () => {
    renderShell("/dash");
    expect(tabNames()).toEqual(["总览"]);
    fireEvent.click(screen.getByText("go-audit"));
    await waitFor(() => expect(tabNames()).toEqual(["总览", "权限与审计"]));
    expect(tablist().querySelector("[aria-selected='true']")?.textContent).toContain("权限与审计");
    // 重复进入：仅激活，不重复开
    fireEvent.click(screen.getByText("go-audit"));
    await waitFor(() => expect(tabNames()).toEqual(["总览", "权限与审计"]));
  });

  it("切换与 keep-alive：两个页签的组件实例常驻，切换不卸载", async () => {
    const { container } = renderShell("/dash");
    fireEvent.click(screen.getByText("go-audit"));
    await waitFor(() => expect(screen.getByText("操作审计")).toBeTruthy());
    fireEvent.click(screen.getByText("go-push"));
    await waitFor(() => expect(screen.getByText("推送渠道")).toBeTruthy());
    // 切回审计页签：两页 DOM 同时存在（keep-alive），审计页为显示态、推送页为隐藏态
    fireEvent.click(screen.getByRole("tab", { name: /权限与审计/ }));
    // keep-alive 包裹层：页签内容外层 display 切换的 div
    const wrapperOf = (text: string): HTMLElement | null => {
      let el: HTMLElement | null = screen.getByText(text);
      while (el && !(el.getAttribute("style") ?? "").includes("display:")) el = el.parentElement;
      return el;
    };
    await waitFor(() => expect(wrapperOf("操作审计")?.getAttribute("style")).toContain("display: block"));
    expect(wrapperOf("推送渠道")?.getAttribute("style")).toContain("display: none");
    expect(container.textContent).toContain("推送渠道");
  });

  it("关闭：点 × 关页签；首页固定无关闭按钮；关闭激活页签后激活相邻页签", async () => {
    renderShell("/dash");
    fireEvent.click(screen.getByText("go-audit"));
    await waitFor(() => expect(screen.getByRole("tab", { name: /权限与审计/ })).toBeTruthy());
    fireEvent.click(screen.getByText("go-push"));
    await waitFor(() => expect(screen.getByRole("tab", { name: /告警推送/ })).toBeTruthy());
    // 首页固定：无关闭按钮
    expect(screen.queryByRole("button", { name: "关闭 总览" })).toBeNull();
    // 关闭激活页签（告警推送）→ 相邻的权限与审计成为激活
    fireEvent.click(screen.getByRole("button", { name: "关闭 告警推送" }));
    await waitFor(() => expect(tabNames()).toEqual(["总览", "权限与审计"]));
    expect(tablist().querySelector("[aria-selected='true']")?.textContent).toContain("权限与审计");
    // 关闭非激活页签：激活不变
    fireEvent.click(screen.getByRole("button", { name: "关闭 权限与审计" }));
    await waitFor(() => expect(tabNames()).toEqual(["总览"]));
    expect(tablist().querySelector("[aria-selected='true']")?.textContent).toContain("总览");
  });

  it("右键菜单：关闭其他 / 关闭全部（首页保留）", async () => {
    renderShell("/dash");
    fireEvent.click(screen.getByText("go-audit"));
    await waitFor(() => expect(screen.getByRole("tab", { name: /权限与审计/ })).toBeTruthy());
    fireEvent.click(screen.getByText("go-push"));
    await waitFor(() => expect(screen.getByRole("tab", { name: /告警推送/ })).toBeTruthy());
    // 右键「权限与审计」→ 关闭其他：仅剩首页与当前（两个 Dropdown 菜单均挂载，取最后打开的一个）
    fireEvent.contextMenu(screen.getByRole("tab", { name: /权限与审计/ }));
    const closeOthersItems = await screen.findAllByText("关闭其他");
    fireEvent.click(closeOthersItems[closeOthersItems.length - 1]);
    await waitFor(() => expect(tabNames()).toEqual(["总览", "权限与审计"]));
    // 右键「总览」→ 关闭全部：仅剩首页
    fireEvent.contextMenu(screen.getByRole("tab", { name: /总览/ }));
    const closeAllItems = await screen.findAllByText("关闭全部");
    fireEvent.click(closeAllItems[closeAllItems.length - 1]);
    await waitFor(() => expect(tabNames()).toEqual(["总览"]));
    expect(tablist().querySelector("[aria-selected='true']")?.textContent).toContain("总览");
  });

  it("刷新恢复：预置存储后恢复页签与激活；关闭全部后刷新只剩首页；恢复后继续开关", async () => {
    // 边界一：正常恢复（刷新时 URL 与激活页签一致，双向同步下激活随 URL）
    localStorage.setItem("taoops_tabs_v1", JSON.stringify({ v: 1, tabs: ["/dash", "/audit", "/push"], active: "/push" }));
    cleanup();
    renderShell("/push");
    expect(tabNames()).toEqual(["总览", "权限与审计", "告警推送"]);
    expect(tablist().querySelector("[aria-selected='true']")?.textContent).toContain("告警推送");
    // 恢复后继续开关
    fireEvent.click(screen.getByText("go-term"));
    await waitFor(() => expect(tabNames()).toEqual(["总览", "权限与审计", "告警推送", "终端"]));
    fireEvent.click(screen.getByRole("button", { name: "关闭 权限与审计" }));
    await waitFor(() => expect(tabNames()).toEqual(["总览", "告警推送", "终端"]));
    // 边界二：关闭全部后刷新 → 只剩首页
    localStorage.setItem("taoops_tabs_v1", JSON.stringify({ v: 1, tabs: ["/dash"], active: "/dash" }));
    cleanup();
    renderShell("/dash");
    expect(tabNames()).toEqual(["总览"]);
    // 脏数据防御：版本键不符或路由失效时回退首页单页签
    localStorage.setItem("taoops_tabs_v1", JSON.stringify({ v: 99, tabs: ["/nope"], active: "/nope" }));
    cleanup();
    renderShell("/dash");
    expect(tabNames()).toEqual(["总览"]);
  });

  it("上限：第 16 个页签被拒，提示可见且未开新页签", async () => {
    const full = ["/dash", "/audit", "/push", "/term", "/backup", "/logclean", "/db-replica", "/ssl", "/totp",
      "/waf", "/migrate", "/lb", "/k8s", "/env", "/ftp"];
    localStorage.setItem("taoops_tabs_v1", JSON.stringify({ v: 1, tabs: full, active: "/ftp" }));
    renderShell("/ftp");
    expect(tabNames().length).toBe(15);
    fireEvent.click(screen.getByText("go-cron"));
    await screen.findByText(/最多同时开 15 个页签/);
    expect(tabNames().length).toBe(15);
    expect(tabNames()).not.toContain("计划任务");
  });
});
