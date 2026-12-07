import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";
import AppDeployPage from "./AppDeploy";

// FR-A24 应用一键部署页前端行为：模板/已部署列表加载、离线告警、
// 部署请求体（template + env 解析）、升级、删除确认、失败路径。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const NODES = [
  { nodeId: "n1aaaaaaaaaaaaaaaaaa", hostname: "web1", commandConnected: true },
];

const TEMPLATES = JSON.stringify({
  templates: [
    {
      id: "wordpress",
      name: "WordPress",
      arch: "x86_64",
      kind: "stack",
      services: [{ name: "wp", image: "wordpress:6", ports: ["80"] }],
    },
  ],
});

const APPS = JSON.stringify({
  apps: [
    { app: "my-site", template_id: "wordpress", images: ["wordpress:6"], deployed_at: "2026-12-01", health: "healthy" },
  ],
});

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/nodes") return Promise.resolve(NODES);
    if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/apps") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      if (body.op === "templates") return Promise.resolve({ exit_code: 0, output: TEMPLATES, request_id: "r" });
      if (body.op === "list") return Promise.resolve({ exit_code: 0, output: APPS, request_id: "r" });
      return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
    }
    return Promise.resolve({});
  });
});

const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).map((el) => el.closest("button")).filter((b): b is HTMLButtonElement => !!b);

function ui(node: React.ReactElement) {
  return render(<ConfigProvider locale={zhCN}>{node}</ConfigProvider>);
}

describe("AppDeployPage", () => {
  it("loads templates and deployed apps on mount", async () => {
    ui(<AppDeployPage />);
    await waitFor(() => expect(screen.getByText("WordPress")).toBeTruthy());
    expect(screen.getByText("多服务")).toBeTruthy();
    expect(screen.getByText("wordpress:6")).toBeTruthy();
    await waitFor(() => expect(screen.getByText("my-site")).toBeTruthy());
    expect(screen.getByText("healthy")).toBeTruthy();
    expect(screen.getByText("2026-12-01")).toBeTruthy();
  });

  it("shows offline warning and disables deploy actions when node offline", async () => {
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes")
        return Promise.resolve([{ nodeId: "n1aaaaaaaaaaaaaaaaaa", hostname: "web1", commandConnected: false }]);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/apps") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "templates") return Promise.resolve({ exit_code: 0, output: TEMPLATES, request_id: "r" });
        return Promise.resolve({ exit_code: 1, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<AppDeployPage />);
    await waitFor(() => expect(screen.getByText("节点命令通道未连接，部署操作不可用")).toBeTruthy());
    await waitFor(() => {
      const deployBtns = btns("一键部署");
      expect(deployBtns.length).toBeGreaterThan(0);
      expect(deployBtns[0]!.disabled).toBe(true);
    });
  });

  it("deploys with template id and parsed env overrides", async () => {
    let deployBody: { op?: string; app?: string; template?: string; env?: Record<string, string> } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/apps") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "templates") return Promise.resolve({ exit_code: 0, output: TEMPLATES, request_id: "r" });
        if (body.op === "list") return Promise.resolve({ exit_code: 0, output: APPS, request_id: "r" });
        if (body.op === "deploy") {
          deployBody = body;
          return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
        }
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<AppDeployPage />);
    await waitFor(() => expect(screen.getByText("WordPress")).toBeTruthy());

    fireEvent.click(btns("一键部署")[0]!);
    await waitFor(() => expect(screen.getByText(/一键部署：WordPress/)).toBeTruthy());
    fireEvent.change(screen.getByPlaceholderText("例如 my-site"), { target: { value: "shop" } });
    fireEvent.change(screen.getByPlaceholderText(/MYSQL_ROOT_PASSWORD/), {
      target: { value: "A=1\nBAD_LINE\nB = 2" },
    });
    fireEvent.click(btns("部署")[0]!);

    await waitFor(() => expect(screen.getByText("部署已提交，健康检查通过后生效")).toBeTruthy());
    await waitFor(() => {
      expect(deployBody).toMatchObject({ op: "deploy", app: "shop", template: "wordpress" });
    });
    expect((deployBody as unknown as { env?: Record<string, string> } | null)?.env).toEqual({ A: "1", B: "2" });
  });

  it("upgrade submits upgrade op for the app", async () => {
    let upgradeBody: { op?: string; app?: string } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/apps") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "templates") return Promise.resolve({ exit_code: 0, output: TEMPLATES, request_id: "r" });
        if (body.op === "list") return Promise.resolve({ exit_code: 0, output: APPS, request_id: "r" });
        if (body.op === "upgrade") {
          upgradeBody = body;
          return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
        }
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<AppDeployPage />);
    await waitFor(() => expect(screen.getByText("my-site")).toBeTruthy());

    fireEvent.click(btns("升级")[0]!);
    await waitFor(() => expect(screen.getByText("升级已提交，失败自动回滚")).toBeTruthy());
    await waitFor(() => expect(upgradeBody).toMatchObject({ op: "upgrade", app: "my-site" }));
  });

  it("removes app after Modal.confirm", async () => {
    let removeBody: { op?: string; app?: string } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/apps") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "templates") return Promise.resolve({ exit_code: 0, output: TEMPLATES, request_id: "r" });
        if (body.op === "list") return Promise.resolve({ exit_code: 0, output: APPS, request_id: "r" });
        if (body.op === "remove") {
          removeBody = body;
          return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
        }
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<AppDeployPage />);
    await waitFor(() => expect(screen.getByText("my-site")).toBeTruthy());

    fireEvent.click(btns("删除")[0]!);
    // Modal.confirm 确认（zhCN 下确认按钮为「确定」）
    const okBtn = await waitFor(() => {
      const b = btns("确定");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(okBtn);
    await waitFor(() => expect(screen.getByText("已删除")).toBeTruthy());
    await waitFor(() => expect(removeBody).toMatchObject({ op: "remove", app: "my-site" }));
  });

  it("deploy failure (exit_code != 0) shows error message", async () => {
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/apps") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "templates") return Promise.resolve({ exit_code: 0, output: TEMPLATES, request_id: "r" });
        if (body.op === "list") return Promise.resolve({ exit_code: 0, output: APPS, request_id: "r" });
        if (body.op === "upgrade")
          return Promise.resolve({ exit_code: 3, output: "compose pull failed", request_id: "r" });
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<AppDeployPage />);
    await waitFor(() => expect(screen.getByText("my-site")).toBeTruthy());

    fireEvent.click(btns("升级")[0]!);
    await waitFor(() => expect(screen.getByText("操作失败：compose pull failed")).toBeTruthy());
  });
});
