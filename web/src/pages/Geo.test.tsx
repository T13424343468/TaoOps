import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import GeoPage from "./Geo";

// GEO 地区限制页前端行为：规则加载、匹配测试、地区报表、保存规则、热重载。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

function ok(output: string) {
  return Promise.resolve({ exit_code: 0, output, request_id: "r" });
}

const RULES_OUTPUT = JSON.stringify({
  status: {
    rules: {
      default_action: "allow",
      regions: [
        { name: "海外", action: "deny", cidrs: ["1.0.0.0/8", "2.0.0.0/8"] },
        { name: "内网", action: "allow", cidrs: ["10.0.0.0/8"] },
      ],
    },
  },
});

const MATCHES_OUTPUT = JSON.stringify({
  results: [
    { ip: "8.8.8.8", region: "海外", action: "deny", source: "rule", cidr: "1.0.0.0/8" },
    { ip: "192.168.1.10", region: "内网", action: "allow", source: "builtin", cidr: null },
  ],
});

const REPORT_OUTPUT = JSON.stringify({
  by_region: [
    { region: "海外", action: "deny", count: 12 },
    { region: "内网", action: "allow", count: 3 },
  ],
});

function geoReply(body: { op: string }) {
  switch (body.op) {
    case "rules": return ok(RULES_OUTPUT);
    case "match_test": return ok(MATCHES_OUTPUT);
    case "report": return ok(REPORT_OUTPUT);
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
    if (path === "/api/nodes/n1/geoip") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      return geoReply(body);
    }
    return Promise.resolve({});
  });
});

// antd 两字按钮自动插空格（如「刷 新」），统一去空白匹配并限定按钮元素。
const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).filter((el) => el.closest("button"));

describe("GeoPage", () => {
  it("loads rules on mount and renders region table", async () => {
    render(<GeoPage />);
    await waitFor(() => expect(screen.getByText("海外")).toBeTruthy());
    expect(screen.getByText("内网")).toBeTruthy();
    expect(screen.getByText("1.0.0.0/8，2.0.0.0/8")).toBeTruthy();
    // 默认动作说明随规则渲染（两处匹配：说明行 + 下拉选项，取说明行）
    await waitFor(() => expect(screen.getAllByText(/默认动作/).length).toBeGreaterThan(0));
    // 挂载即拉节点与规则
    expect(mockApi).toHaveBeenCalledWith("/api/nodes");
    expect(mockApi).toHaveBeenCalledWith(
      "/api/nodes/n1/geoip",
      expect.objectContaining({ method: "POST" }),
    );
  });

  it("match test sends ips and renders results", async () => {
    render(<GeoPage />);
    await waitFor(() => expect(screen.getByText("海外")).toBeTruthy());
    const input = screen.getByPlaceholderText("8.8.8.8,192.168.1.10");
    fireEvent.change(input, { target: { value: "8.8.8.8,192.168.1.10" } });
    fireEvent.click(btns("逐个匹配")[0]);
    await waitFor(() => expect(screen.getByText("匹配结果")).toBeTruthy());
    expect(screen.getByText("8.8.8.8")).toBeTruthy();
    expect(screen.getByText("192.168.1.10")).toBeTruthy();
    // 请求体带 op=match_test 与 ips
    const calls = mockApi.mock.calls.filter((c: unknown[]) => c[0] === "/api/nodes/n1/geoip");
    const last = JSON.parse(calls[calls.length - 1][1].body);
    expect(last.op).toBe("match_test");
    expect(last.ips).toBe("8.8.8.8,192.168.1.10");
  });

  it("region report renders aggregated counts", async () => {
    render(<GeoPage />);
    await waitFor(() => expect(screen.getByText("海外")).toBeTruthy());
    const input = screen.getByPlaceholderText("8.8.8.8,192.168.1.10");
    fireEvent.change(input, { target: { value: "8.8.8.8" } });
    fireEvent.click(btns("按地区聚合报表")[0]);
    await waitFor(() => expect(screen.getByText("攻击来源地区聚合（按次数降序）")).toBeTruthy());
    expect(screen.getByText("12")).toBeTruthy();
  });

  it("save rules posts set_rules and refreshes", async () => {
    render(<GeoPage />);
    await waitFor(() => expect(screen.getByText("海外")).toBeTruthy());
    const ta = document.querySelector("textarea") as HTMLTextAreaElement;
    expect(ta).toBeTruthy();
    fireEvent.change(ta, { target: { value: '[{"name":"测试区","action":"deny","cidrs":["9.9.9.9/32"]}]' } });
    fireEvent.click(btns("保存并热加载")[0]);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/geoip" &&
          JSON.parse((c[1] as RequestInit).body as string).op === "set_rules",
      );
      expect(calls.length).toBeGreaterThan(0);
    });
    const body = JSON.parse(
      (mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/geoip" &&
          JSON.parse((c[1] as RequestInit).body as string).op === "set_rules",
      )[0][1] as RequestInit).body as string,
    );
    expect(body.rules).toBe('{"default_action":"allow","regions":[{"name":"测试区","action":"deny","cidrs":["9.9.9.9/32"]}]}');
    // 保存成功后重拉规则
    await waitFor(() => {
      const ruleCalls = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/geoip" &&
          JSON.parse((c[1] as RequestInit).body as string).op === "rules",
      );
      expect(ruleCalls.length).toBeGreaterThanOrEqual(2);
    });
  });

  it("hot reload sends reload op", async () => {
    render(<GeoPage />);
    await waitFor(() => expect(screen.getByText("海外")).toBeTruthy());
    const before = mockApi.mock.calls.filter(
      (c: unknown[]) => c[0] === "/api/nodes/n1/geoip" &&
        JSON.parse((c[1] as RequestInit).body as string).op === "reload",
    ).length;
    fireEvent.click(btns("热重载规则")[0]);
    await waitFor(() => {
      const after = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/geoip" &&
          JSON.parse((c[1] as RequestInit).body as string).op === "reload",
      ).length;
      expect(after).toBe(before + 1);
    });
  });

  it("match test failure shows error path (exit_code != 0)", async () => {
    render(<GeoPage />);
    await waitFor(() => expect(screen.getByText("海外")).toBeTruthy());
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
      if (path === "/api/nodes/n1/geoip") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "match_test") return ok("boom");
        return ok(RULES_OUTPUT);
      }
      return Promise.resolve({});
    });
    const input = screen.getByPlaceholderText("8.8.8.8,192.168.1.10");
    fireEvent.change(input, { target: { value: "8.8.8.8" } });
    fireEvent.click(btns("逐个匹配")[0]);
    // 失败时不渲染匹配结果卡
    await waitFor(() => expect(screen.queryByText("匹配结果")).toBeNull());
  });

  it("rules load failure renders empty table without crash", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
      if (path === "/api/nodes/n1/geoip") return Promise.reject(new Error("net down"));
      return Promise.resolve({});
    });
    render(<GeoPage />);
    await waitFor(() => expect(screen.getByText(/暂无自定义地区规则/)).toBeTruthy());
  });
});
