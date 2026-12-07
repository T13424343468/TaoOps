import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import NodesPage from "./Nodes";

// FR-A30 多机批量下发页前端行为：节点加载、批量执行请求体（nodeIds 对齐服务端 DTO）、
// 结果渲染、失败路径。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const NODES = [
  { nodeId: "n1aaaaaaaaaaaaaaaaaa", hostname: "web1", commandConnected: true },
  { nodeId: "n2bbbbbbbbbbbbbbbbbb", hostname: "db1", commandConnected: false },
];

const BATCH_OK = {
  batch_id: "b1234567890abcdef",
  module: "sysinfo",
  success_count: 1,
  failure_count: 0,
  nodes: [
    { node_id: "n1aaaaaaaaaaaaaaaaaa", status: "success", exit_code: 0, output: "cpu=12%", request_id: "r" },
  ],
};

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string) => {
    if (path === "/api/nodes") return Promise.resolve(NODES);
    return Promise.resolve({});
  });
});

const norm = (s: string) => s.replace(/\s+/g, "");

async function selectNode() {
  // 打开多选下拉并选中 web1
  const combo = screen.getAllByText("选择在线节点（离线节点不可选）")[0];
  fireEvent.mouseDown(combo!);
  const opt = await waitFor(() => {
    const o = screen.getAllByText("web1 (n1aaaaaa)").filter((el) => !el.closest("button"));
    expect(o.length).toBeGreaterThan(0);
    return o[0]!;
  });
  fireEvent.click(opt);
}

describe("NodesPage", () => {
  it("loads nodes on mount; offline node not offered", async () => {
    render(<NodesPage />);
    fireEvent.mouseDown(screen.getAllByText("选择在线节点（离线节点不可选）")[0]!);
    await waitFor(() => expect(screen.getAllByText("web1 (n1aaaaaa)").length).toBeGreaterThan(0));
    expect(screen.queryByText("db1 (n2bbbbbb)")).toBeNull();
  });

  it("nodes load failure is silent (no crash, empty select)", async () => {
    mockApi.mockImplementation(() => Promise.reject(new Error("offline")));
    render(<NodesPage />);
    await waitFor(() => expect(screen.getByText("多机批量下发")).toBeTruthy());
    // 执行按钮因未选节点禁用（文案含台数）
    const runBtn = screen
      .getAllByText(/执行/, { normalizer: norm })
      .map((el) => el.closest("button"))
      .filter((b): b is HTMLButtonElement => !!b)[0];
    expect(runBtn).toBeTruthy();
    expect(runBtn!.disabled).toBe(true);
  });

  it("runs batch with camelCase nodeIds body and renders result", async () => {
    let batchBody: { module?: string; args?: string[]; nodeIds?: string[] } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/batch") {
        batchBody = JSON.parse(String(init?.body ?? "{}"));
        return Promise.resolve(BATCH_OK);
      }
      return Promise.resolve({});
    });
    render(<NodesPage />);
    await selectNode();

    const runBtn = screen
      .getAllByText(/执行/, { normalizer: norm })
      .map((el) => el.closest("button"))
      .filter((b): b is HTMLButtonElement => !!b)[0]!;
    await waitFor(() => expect(runBtn.disabled).toBe(false));
    fireEvent.click(runBtn);

    await waitFor(() => expect(screen.getByText(/执行结果 b1234567/)).toBeTruthy());
    await waitFor(() => {
      expect(batchBody).toMatchObject({
        // 服务端契约：module 为完整 handler 名（如 sysinfo.overview），args 为附加参数
        module: "sysinfo.overview",
        args: [],
        nodeIds: ["n1aaaaaaaaaaaaaaaaaa"],
      });
    });
    expect(screen.getByText("cpu=12%")).toBeTruthy();
    expect(screen.getByText("success")).toBeTruthy();
  });

  it("partial failure shows warning message", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/batch") {
        return Promise.resolve({ ...BATCH_OK, success_count: 0, failure_count: 1 });
      }
      return Promise.resolve({});
    });
    render(<NodesPage />);
    await selectNode();
    const runBtn = screen
      .getAllByText(/执行/, { normalizer: norm })
      .map((el) => el.closest("button"))
      .filter((b): b is HTMLButtonElement => !!b)[0]!;
    await waitFor(() => expect(runBtn.disabled).toBe(false));
    fireEvent.click(runBtn);
    await waitFor(() => expect(screen.getByText("0 台成功，1 台失败")).toBeTruthy());
  });

  it("batch request failure shows error message", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/batch") return Promise.reject(new Error("rate limited"));
      return Promise.resolve({});
    });
    render(<NodesPage />);
    await selectNode();
    const runBtn = screen
      .getAllByText(/执行/, { normalizer: norm })
      .map((el) => el.closest("button"))
      .filter((b): b is HTMLButtonElement => !!b)[0]!;
    await waitFor(() => expect(runBtn.disabled).toBe(false));
    fireEvent.click(runBtn);
    await waitFor(() => expect(screen.getByText("rate limited")).toBeTruthy());
  });
});
