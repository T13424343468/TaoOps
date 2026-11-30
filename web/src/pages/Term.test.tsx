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

function b64(s: string): string {
  return btoa(unescape(encodeURIComponent(s)));
}

function ok(output: string) {
  return Promise.resolve({ exit_code: 0, output, request_id: "r" });
}

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string) => {
    if (path === "/api/nodes") {
      return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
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
    fireEvent.click(screen.getByText("加载录像列表"));
    await waitFor(() => expect(screen.getByText("term-0001")).toBeTruthy());
    expect(screen.getByText(/abcd1234efgh/)).toBeTruthy();
    expect(screen.getByText("未校验")).toBeTruthy();
  });

  it("replays recording on a timeline", async () => {
    render(<TermPage />);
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
    fireEvent.click(screen.getByText("加载录像列表"));
    await waitFor(() => expect(screen.getByText("term-0001")).toBeTruthy());
    fireEvent.click(screen.getByText("校验"));
    await waitFor(() => expect(screen.getByText("通过")).toBeTruthy());
    expect(mockApi).toHaveBeenCalledWith(
      expect.stringContaining("/term/recordings/term-0001-1700000000000000000/verify"),
    );
  });
});
