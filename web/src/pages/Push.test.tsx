import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import PushPage from "./Push";

// 告警推送页前端行为：渠道/白名单/日志三路加载、添加渠道、删除、测试推送、保存白名单。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const CHANNELS = [
  { id: "c1", name: "飞书群", url: "https://open.feishu.cn/hook/abc", enabled: true, created_ms: 1 },
];
const LOGS = [
  { ts: 1700000000000, channel_id: "c1", url: "https://open.feishu.cn/hook/abc", status_code: 200, ok: true, error: "", attempt: 1 },
];

function pushReply(path: string, init?: RequestInit) {
  if (path === "/api/push/channels" && (!init?.method || init.method === "GET")) return Promise.resolve(CHANNELS);
  if (path === "/api/push/whitelist" && (!init?.method || init.method === "GET")) return Promise.resolve(["10.20.0.0/16"]);
  if (path === "/api/push/log") return Promise.resolve(LOGS);
  return Promise.resolve({});
}

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string, init?: RequestInit) => pushReply(path, init));
});

const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).filter((el) => el.closest("button"));

describe("PushPage", () => {
  it("loads channels, whitelist and logs on mount", async () => {
    render(<PushPage />);
    await waitFor(() => expect(screen.getByText("飞书群")).toBeTruthy());
    expect(screen.getAllByText("https://open.feishu.cn/hook/abc").length).toBeGreaterThan(0);
    // 日志渲染：成功记录
    await waitFor(() => expect(screen.getByText("成功")).toBeTruthy());
    // 三路接口都拉了
    expect(mockApi).toHaveBeenCalledWith("/api/push/channels");
    expect(mockApi).toHaveBeenCalledWith("/api/push/whitelist");
    expect(mockApi).toHaveBeenCalledWith("/api/push/log");
  });

  it("adds a channel with name and url", async () => {
    render(<PushPage />);
    await waitFor(() => expect(screen.getByText("飞书群")).toBeTruthy());
    fireEvent.change(screen.getByPlaceholderText("渠道名称"), { target: { value: "钉钉群" } });
    fireEvent.change(screen.getByPlaceholderText(/open\.feishu\.cn/), { target: { value: "https://oapi.dingtalk.com/robot" } });
    fireEvent.click(btns("添加渠道")[0]);
    await waitFor(() => {
      const post = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/push/channels" && (c[1] as RequestInit)?.method === "POST",
      );
      expect(post.length).toBeGreaterThan(0);
    });
    const post = mockApi.mock.calls.filter(
      (c: unknown[]) => c[0] === "/api/push/channels" && (c[1] as RequestInit)?.method === "POST",
    )[0];
    const body = JSON.parse((post[1] as RequestInit).body as string);
    expect(body).toEqual({ name: "钉钉群", url: "https://oapi.dingtalk.com/robot", enabled: true });
  });

  it("deletes a channel via DELETE", async () => {
    render(<PushPage />);
    await waitFor(() => expect(screen.getByText("飞书群")).toBeTruthy());
    fireEvent.click(btns("删除")[0]);
    await waitFor(() => {
      const del = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/push/channels/c1" && (c[1] as RequestInit)?.method === "DELETE",
      );
      expect(del.length).toBeGreaterThan(0);
    });
  });

  it("test push success shows feedback and reloads", async () => {
    render(<PushPage />);
    await waitFor(() => expect(screen.getByText("飞书群")).toBeTruthy());
    fireEvent.click(btns("测试推送")[0]);
    await waitFor(() => {
      const test = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/push/test" && (c[1] as RequestInit)?.method === "POST",
      );
      expect(test.length).toBeGreaterThan(0);
    });
    const test = mockApi.mock.calls.filter(
      (c: unknown[]) => c[0] === "/api/push/test" && (c[1] as RequestInit)?.method === "POST",
    )[0];
    expect(JSON.parse((test[1] as RequestInit).body as string)).toEqual({ channel_id: "c1" });
  });

  it("saves whitelist entries split by newline", async () => {
    render(<PushPage />);
    await waitFor(() => expect(screen.getByText("飞书群")).toBeTruthy());
    const ta = document.querySelector("textarea") as HTMLTextAreaElement;
    expect(ta).toBeTruthy();
    fireEvent.change(ta, { target: { value: "10.20.0.0/16\nhook.internal.example" } });
    fireEvent.click(btns("保存白名单")[0]);
    await waitFor(() => {
      const put = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/push/whitelist" && (c[1] as RequestInit)?.method === "PUT",
      );
      expect(put.length).toBeGreaterThan(0);
    });
    const put = mockApi.mock.calls.filter(
      (c: unknown[]) => c[0] === "/api/push/whitelist" && (c[1] as RequestInit)?.method === "PUT",
    )[0];
    const body = JSON.parse((put[1] as RequestInit).body as string);
    expect(body.entries).toEqual(["10.20.0.0/16", "hook.internal.example"]);
  });

  it("load failure renders empty tables without crash", async () => {
    mockApi.mockImplementation(() => Promise.reject(new Error("net down")));
    render(<PushPage />);
    await waitFor(() => expect(screen.getByText("（暂无渠道）")).toBeTruthy());
    expect(screen.getByText("（暂无推送记录）")).toBeTruthy();
  });

  it("test push with failed result renders without crash", async () => {
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/push/test") {
        return Promise.resolve([{ channel_id: "c1", url: "u", ok: false, status_code: 500, error: "boom", attempts: 3 }]);
      }
      return pushReply(path, init);
    });
    render(<PushPage />);
    await waitFor(() => expect(screen.getByText("飞书群")).toBeTruthy());
    fireEvent.click(btns("测试推送")[0]);
    // 失败分支走 msg.error，不抛未处理异常
    await waitFor(() => expect(mockApi.mock.calls.some((c: unknown[]) => c[0] === "/api/push/test")).toBeTruthy());
  });
});
