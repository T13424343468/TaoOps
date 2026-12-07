import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import AiPage from "./Ai";

// FR-A29 AI 运维建议页前端行为：节点加载与默认选中、建议加载、深度分析、失败路径。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const NODES = [
  { nodeId: "n1aaaaaaaaaaaaaaaaaa", hostname: "web1", commandConnected: true },
  { nodeId: "n2bbbbbbbbbbbbbbbbbb", hostname: "db1", commandConnected: false },
];

const ADVICE = {
  id: "a1",
  level: "warn",
  title: "内存使用偏高",
  basis: "内存使用率 92%，超过告警阈值",
  action_link: "/monitor",
  action_text: "查看监控",
};

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string) => {
    if (path === "/api/nodes") return Promise.resolve(NODES);
    if (path === "/api/advice/n1aaaaaaaaaaaaaaaaaa") {
      return Promise.resolve({ advices: [ADVICE] });
    }
    return Promise.resolve({});
  });
});

describe("AiPage", () => {
  it("loads nodes on mount, selects first online node and renders advice", async () => {
    render(<AiPage />);
    await waitFor(() =>
      expect(screen.getByText("内存使用偏高")).toBeTruthy()
    );
    expect(screen.getByText("内存使用率 92%，超过告警阈值")).toBeTruthy();
    expect(screen.getByText("查看监控")).toBeTruthy();
  });

  it("shows empty hint when advice list is empty", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/advice/n1aaaaaaaaaaaaaaaaaa") return Promise.resolve({ advices: [] });
      return Promise.resolve({});
    });
    render(<AiPage />);
    await waitFor(() => expect(screen.getByText("暂无建议：各项指标正常")).toBeTruthy());
  });

  it("refresh button reloads advice for selected node", async () => {
    render(<AiPage />);
    await waitFor(() => expect(screen.getByText("内存使用偏高")).toBeTruthy());
    const refreshBtn = screen
      .getAllByText("刷 新")
      .filter((el) => el.closest("button"))[0];
    expect(refreshBtn).toBeTruthy();
    const before = mockApi.mock.calls.filter((c) => c[0] === "/api/advice/n1aaaaaaaaaaaaaaaaaa").length;
    fireEvent.click(refreshBtn!);
    await waitFor(() => {
      const after = mockApi.mock.calls.filter((c) => c[0] === "/api/advice/n1aaaaaaaaaaaaaaaaaa").length;
      expect(after).toBeGreaterThan(before);
    });
  });

  it("deep analysis renders analysis text", async () => {
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/advice/n1aaaaaaaaaaaaaaaaaa") return Promise.resolve({ advices: [ADVICE] });
      if (path === "/api/advice/n1aaaaaaaaaaaaaaaaaa/analyze") {
        expect(init?.method).toBe("POST");
        return Promise.resolve({ advice: "建议扩容内存至 8G" });
      }
      return Promise.resolve({});
    });
    render(<AiPage />);
    await waitFor(() => expect(screen.getByText("内存使用偏高")).toBeTruthy());
    const analyzeBtn = screen
      .getAllByText("深度分析")
      .filter((el) => el.closest("button"))[0];
    fireEvent.click(analyzeBtn!);
    await waitFor(() => expect(screen.getByText("建议扩容内存至 8G")).toBeTruthy());
    expect(screen.getByText("深度分析（外接模式）")).toBeTruthy();
  });

  it("advice load failure shows error message", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/advice/n1aaaaaaaaaaaaaaaaaa") return Promise.reject(new Error("boom"));
      return Promise.resolve({});
    });
    render(<AiPage />);
    await waitFor(() => expect(screen.getByText("加载建议失败")).toBeTruthy());
    // 失败后建议区回落到空态
    await waitFor(() => expect(screen.getByText("暂无建议：各项指标正常")).toBeTruthy());
  });

  it("analyze failure shows error message", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/advice/n1aaaaaaaaaaaaaaaaaa") return Promise.resolve({ advices: [ADVICE] });
      if (path === "/api/advice/n1aaaaaaaaaaaaaaaaaa/analyze") return Promise.reject(new Error("endpoint not set"));
      return Promise.resolve({});
    });
    render(<AiPage />);
    await waitFor(() => expect(screen.getByText("内存使用偏高")).toBeTruthy());
    const analyzeBtn = screen
      .getAllByText("深度分析")
      .filter((el) => el.closest("button"))[0];
    fireEvent.click(analyzeBtn!);
    await waitFor(() => expect(screen.getByText("endpoint not set")).toBeTruthy());
  });
});
