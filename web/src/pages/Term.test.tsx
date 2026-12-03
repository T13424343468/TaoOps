import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import TermPage, { parseCast } from "./Term";

// FR-B7-1 前端行为：录像列表加载、回放时间轴渲染、完整性校验触发。
vi.mock("../api/client", () => ({
  api: vi.fn(),
  wsUrl: (nodeId: string, kind: string) => `ws://test/${nodeId}/${kind}`,
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

// jsdom 环境无 WebSocket 实现时仅挂空壳，避免终端区干扰录像区断言。
class FakeWebSocket {
  onopen: (() => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onmessage: (() => void) | null = null;
  close() {}
  send() {}
}
// @ts-expect-error test stub
globalThis.WebSocket = FakeWebSocket;

const CAST = [
  '{"version":2,"width":80,"height":24,"timestamp":1700000000,"session":"term-0001"}',
  '{"time":0.001,"event_type":"o","event_data":"hello\\n"}',
  '{"time":0.25,"event_type":"o","event_data":"world"}',
].join("\n");

const REC_LIST = JSON.stringify([
  {
    id: "term-0001-1700000000000000000",
    session: "term-0001",
    file: "term-0001-1700000000000000000.cast",
    created_ms: 1700000000000,
    closed_ms: 1700000001000,
    events: 2,
    bytes: CAST.length,
    sha256: "abcd1234efgh5678",
  },
]);

// FR-B7-3/B7-4 扩展操作桩：按 op 返回对应数据。
const PF_STATUS = JSON.stringify([
  {
    id: "pf-1", name: "mysql", mode: "local", listen_addr: "0.0.0.0:8080",
    target_addr: "127.0.0.1:3306", enabled: true, running: true,
  },
]);
const SNIP_LIST = JSON.stringify([
  { id: "snip-1", name: "disk", command: "df -h", description: "磁盘", tags: "ops", created_at: 1700000000 },
]);

function extReply(output: string) {
  return ok(output);
}

function b64(s: string): string {
  return btoa(unescape(encodeURIComponent(s)));
}

function ok(output: string) {
  return Promise.resolve({ exit_code: 0, output, request_id: "r" });
}

// 缺陷②修复适配：终端页节点下拉改接真实 /api/nodes，交互前等待节点加载完成，
// 保证后续扩展操作调用携带已就绪的 nodeId（测试桩返回 n1/h1）。
const waitNodeLoaded = () => waitFor(() => expect(screen.getByText("h1 (n1)")).toBeTruthy());

afterEach(async () => {
  // 先冲掉挂起的 React 调度宏任务（MessageChannel 回调），避免 jsdom
  // 环境拆除后 window 已删才触发 performWorkUntilDeadline 的竞态崩溃。
  await new Promise((r) => setTimeout(r, 0));
  cleanup();
});

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/nodes") {
      return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
    }
    if (path.endsWith("/term/ext")) {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      switch (body.op) {
        case "pf_status": return extReply(PF_STATUS);
        case "cmd_list": return extReply(SNIP_LIST);
        case "cmd_run": return extReply("total 4\n-rw-r--r-- 1 root root");
        default: return extReply(`${body.op} ok`);
      }
    }
    if (path.endsWith("/term/recordings")) {
      return ok(REC_LIST);
    }
    if (path.includes("/replay")) {
      return ok(JSON.stringify({ total: CAST.length, size: CAST.length, data_b64: b64(CAST), sha256: "abcd1234" }));
    }
    if (path.includes("/verify")) {
      return ok(JSON.stringify({ id: "rec-1", ok: true, reason: "" }));
    }
    return Promise.resolve({});
  });
});

describe("parseCast (asciicast v2)", () => {
  it("parses header and output events", () => {
    const { events, error } = parseCast(CAST);
    expect(error).toBeUndefined();
    expect(events).toHaveLength(2);
    expect(events[0].event_data).toBe("hello\n");
    expect(events[1].time).toBeCloseTo(0.25);
  });

  it("rejects unsupported version", () => {
    const { events, error } = parseCast('{"version":9}\n{"time":0,"event_type":"o","event_data":"x"}');
    expect(events).toHaveLength(0);
    expect(error).toContain("版本");
  });

  it("flags corrupted event line", () => {
    const { error } = parseCast('{"version":2}\nnot-json');
    expect(error).toContain("损坏");
  });
});

describe("TermPage FR-B7-1 recordings", () => {
  it("loads recording list and renders entries", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("加载录像列表"));
    await waitFor(() => expect(screen.getByText("term-0001")).toBeTruthy());
    expect(screen.getByText(/abcd1234efgh/)).toBeTruthy();
    expect(screen.getByText("未校验")).toBeTruthy();
  });

  it("replays recording on a timeline", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("加载录像列表"));
    await waitFor(() => expect(screen.getByText("term-0001")).toBeTruthy());
    fireEvent.click(screen.getByText("回放"));
    await waitFor(() => expect(screen.getByTestId("term-replay")).toBeTruthy());
    const box = screen.getByTestId("term-replay").textContent ?? "";
    expect(box).toContain("+0.001s");
    expect(box).toContain("hello");
    expect(box).toContain("world");
  });

  it("verify triggers endpoint and shows pass tag", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("加载录像列表"));
    await waitFor(() => expect(screen.getByText("term-0001")).toBeTruthy());
    fireEvent.click(screen.getByText("校验"));
    await waitFor(() => expect(screen.getByText("通过")).toBeTruthy());
    expect(mockApi).toHaveBeenCalledWith(
      expect.stringContaining("/term/recordings/term-0001-1700000000000000000/verify"),
    );
  });
});

describe("TermPage FR-B7-3 port forwarding", () => {
  it("loads pf status and renders rules", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("刷新状态"));
    await waitFor(() => expect(screen.getByText("mysql")).toBeTruthy());
    expect(screen.getByText("0.0.0.0:8080")).toBeTruthy();
    expect(screen.getByText("127.0.0.1:3306")).toBeTruthy();
    expect(screen.getByText("运行中")).toBeTruthy();
  });

  it("adds a rule via pf_add and reloads", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.change(screen.getByPlaceholderText("规则名称"), { target: { value: "redis" } });
    fireEvent.change(screen.getByPlaceholderText("监听 0.0.0.0:8080"), { target: { value: "0.0.0.0:6379" } });
    fireEvent.change(screen.getByPlaceholderText("目标 127.0.0.1:3306"), { target: { value: "127.0.0.1:6379" } });
    fireEvent.click(screen.getByText("添加规则"));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/term/ext" && init && JSON.parse(String(init.body)).op === "pf_add");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({
        op: "pf_add", name: "redis", listen: "0.0.0.0:6379", target: "127.0.0.1:6379",
      });
    });
  });

  it("toggles rule enabled via pf_set", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("刷新状态"));
    await waitFor(() => expect(screen.getByText("mysql")).toBeTruthy());
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/term/ext" && init && JSON.parse(String(init.body)).op === "pf_set");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "pf_set", id: "pf-1", enabled: "false" });
    });
  });

  it("removes a rule via pf_remove", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("刷新状态"));
    await waitFor(() => expect(screen.getByText("mysql")).toBeTruthy());
    fireEvent.click(screen.getByText("删除"));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/term/ext" && init && JSON.parse(String(init.body)).op === "pf_remove");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "pf_remove", id: "pf-1" });
    });
  });
});

describe("TermPage FR-B7-4 command library", () => {
  it("loads snippet list and renders entries", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("刷新列表"));
    await waitFor(() => expect(screen.getByText("disk")).toBeTruthy());
    expect(screen.getByText("df -h")).toBeTruthy();
    expect(screen.getByText("ops")).toBeTruthy();
  });

  it("adds a snippet via cmd_add", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.change(screen.getByPlaceholderText("片段名称"), { target: { value: "mem" } });
    fireEvent.change(screen.getByPlaceholderText("命令，如 systemctl status nginx"), { target: { value: "free -m" } });
    fireEvent.click(screen.getByText("添加片段"));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/term/ext" && init && JSON.parse(String(init.body)).op === "cmd_add");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "cmd_add", name: "mem", command: "free -m" });
    });
  });

  it("runs a snippet and shows output", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("刷新列表"));
    await waitFor(() => expect(screen.getByText("disk")).toBeTruthy());
    fireEvent.click(screen.getAllByText("运行").find((el) => el.closest("button")) as HTMLElement);
    await waitFor(() => expect(screen.getByTestId("snip-run-output")).toBeTruthy());
    expect(screen.getByTestId("snip-run-output").textContent).toContain("total 4");
    const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/term/ext" && init && JSON.parse(String(init.body)).op === "cmd_run");
    expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "cmd_run", id: "snip-1" });
  });

  it("edits a snippet via cmd_update", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("刷新列表"));
    await waitFor(() => expect(screen.getByText("disk")).toBeTruthy());
    fireEvent.click(screen.getByText(/编\s*辑/));
    await waitFor(() => expect(screen.getByText("保存修改")).toBeTruthy());
    fireEvent.change(screen.getByPlaceholderText("片段名称"), { target: { value: "disk2" } });
    fireEvent.click(screen.getByText("保存修改"));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/term/ext" && init && JSON.parse(String(init.body)).op === "cmd_update");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "cmd_update", id: "snip-1", name: "disk2" });
    });
  });

  it("removes a snippet via cmd_remove", async () => {
    render(<TermPage />);
    await waitNodeLoaded();
    fireEvent.click(screen.getByText("刷新列表"));
    await waitFor(() => expect(screen.getByText("disk")).toBeTruthy());
    fireEvent.click(screen.getByText("删除"));
    await waitFor(() => {
      const call = mockApi.mock.calls.find(([p, init]) => p === "/api/nodes/n1/term/ext" && init && JSON.parse(String(init.body)).op === "cmd_remove");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toMatchObject({ op: "cmd_remove", id: "snip-1" });
    });
  });
});
