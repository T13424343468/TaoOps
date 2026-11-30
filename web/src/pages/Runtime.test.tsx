import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import RuntimePage from "./Runtime";

// WP32 运行时页前端行为：项目/守护规则加载、启停、状态、巡检、开关与删除。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

function ok(output: string) {
  return Promise.resolve({ exit_code: 0, output, request_id: "r" });
}

const PROJECTS = JSON.stringify({
  projects: [
    {
      id: "p-1", name: "web1", kind: "node", start_cmd: "node,server.js",
      work_dir: "/srv/web", port: 3000, autostart: true, created_at: "2026-11-30",
    },
  ],
});

const RULES = JSON.stringify({
  rules: [
    {
      id: "g-1", name: "myapp", match: "myapp", match_mode: "name",
      restart_cmd: "systemctl,restart,myapp", cooldown_sec: 60, enabled: true,
    },
  ],
});

function runtimeReply(body: { op: string }) {
  switch (body.op) {
    case "project_list": return ok(PROJECTS);
    case "list": return ok(RULES);
    case "project_status": return ok(JSON.stringify({ id: "p-1", running: true, pids: [1234], port_open: true }));
    case "check": return ok(JSON.stringify({ status: [{ id: "g-1", alive: true, pids: [999], restarted: false }] }));
    default: return ok("");
  }
}

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/nodes") {
      return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
    }
    if (path === "/api/nodes/n1/runtime") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      return runtimeReply(body);
    }
    return Promise.resolve({});
  });
});

async function gotoGuardTab() {
  fireEvent.click(screen.getByText("进程守护"));
  await waitFor(() => expect(screen.getByText("myapp (g-1)")).toBeTruthy());
}


// antd 两字按钮自动插空格（如「启 动」），统一去空白匹配并限定按钮元素。
const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).filter((el) => el.closest("button"));

describe("RuntimePage projects", () => {
  it("loads project list and guard rules on mount", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    expect(screen.getByText("Node.js")).toBeTruthy();
    expect(screen.getByText("node,server.js")).toBeTruthy();
    expect(screen.getByText("/srv/web")).toBeTruthy();
    await gotoGuardTab();
    expect(screen.getByText("进程名")).toBeTruthy();
    expect(screen.getByText("systemctl,restart,myapp")).toBeTruthy();
    expect(screen.getByText("60s")).toBeTruthy();
  });

  it("starts and stops a project", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    fireEvent.click(btns("启动")[0]);
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "project_start");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "project_start", id: "p-1" });
    });
    fireEvent.click(btns("停止")[0]);
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "project_stop");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "project_stop", id: "p-1" });
    });
  });

  it("queries project status and renders running tag", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    fireEvent.click(btns("状态")[0]);
    await waitFor(() => expect(screen.getAllByText("运行中").length).toBeGreaterThan(0));
    const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "project_status");
    expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "project_status", id: "p-1" });
  });

  it("creates a project via modal", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    fireEvent.click(screen.getByText("新建项目"));
    await waitFor(() => expect(screen.getByText("选择类型")).toBeTruthy());
    fireEvent.change(screen.getByPlaceholderText("web1"), { target: { value: "api1" } });
    fireEvent.change(screen.getByPlaceholderText("官网"), { target: { value: "接口服务" } });
    // antd Select：mousedown 展开下拉，点选 Node.js 选项
    fireEvent.mouseDown(screen.getByText("选择类型"));
    await waitFor(() => {
      const opt = screen.getAllByText("Node.js").find((el) => el.className.includes("ant-select-item-option-content"));
      expect(opt).toBeTruthy();
    });
    const opt = screen.getAllByText("Node.js").find((el) => el.className.includes("ant-select-item-option-content"))!;
    fireEvent.click(opt);
    fireEvent.change(screen.getByPlaceholderText("node,server.js"), { target: { value: "python,app.py" } });
    fireEvent.change(screen.getByPlaceholderText("/srv/web"), { target: { value: "/srv/api" } });
    fireEvent.click(btns("创建")[0]);
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "project_create");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({
        op: "project_create", id: "api1", name: "接口服务", kind: "node",
        start_cmd: "python,app.py", work_dir: "/srv/api",
      });
    });
  });

  it("deletes a project via popconfirm", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    fireEvent.click(btns("删除")[0]);
    fireEvent.click(await waitFor(() => screen.getByText("OK")));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "project_delete");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "project_delete", id: "p-1" });
    });
  });
});

describe("RuntimePage guard rules", () => {
  it("runs guard check and renders alive tags", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    await gotoGuardTab();
    fireEvent.click(screen.getByText("立即巡检"));
    await waitFor(() => expect(screen.getByText("存活")).toBeTruthy());
    const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "check");
    expect(call).toBeTruthy();
  });

  it("toggles rule enabled via set", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    await gotoGuardTab();
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "set");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "set", id: "g-1", enabled: false });
    });
  });

  it("deletes a rule via popconfirm", async () => {
    render(<RuntimePage />);
    await waitFor(() => expect(screen.getByText("web1 (p-1)")).toBeTruthy());
    await gotoGuardTab();
    fireEvent.click(btns("删除").at(-1)!);
    fireEvent.click(await waitFor(() => screen.getByText("OK")));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/runtime" && init && JSON.parse(String(init.body)).op === "delete");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "delete", id: "g-1" });
    });
  });
});
