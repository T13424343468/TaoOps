import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import FwPage from "./Fw";

// 主机防火墙与防篡改页前端行为：审计与防篡改状态加载、规则下发、回滚、失败路径。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const NODES = [
  { nodeId: "n1aaaaaaaaaaaaaaaaaa", hostname: "web1", commandConnected: true },
];

const AUDIT = JSON.stringify({
  entries: [
    { time: "2026-12-07 10:00:00", action: "allow", port: 443, proto: "tcp", rollback: "ufw delete allow 443/tcp" },
  ],
});

const TG_STATUS = JSON.stringify({ mode: "watch", paths: ["/etc/nginx"], events_written: 3 });

function fwReply(body: { op: string }) {
  switch (body.op) {
    case "audit": return { exit_code: 0, output: AUDIT, request_id: "r" };
    default: return { exit_code: 0, output: "{}", request_id: "r" };
  }
}

function tgReply(body: { op: string }) {
  switch (body.op) {
    case "status": return { exit_code: 0, output: TG_STATUS, request_id: "r" };
    default: return { exit_code: 0, output: "{}", request_id: "r" };
  }
}

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/nodes") return Promise.resolve(NODES);
    if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/fw") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      return Promise.resolve(fwReply(body));
    }
    if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/tamperguard") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      return Promise.resolve(tgReply(body));
    }
    return Promise.resolve({});
  });
});

const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).filter((el) => el.closest("button"));
// Popconfirm 确认按钮在弹层内；触发按钮与确认按钮可能同名，须限定 .ant-popover 作用域。
const popoverBtns = (name: string) =>
  screen
    .getAllByText(name, { normalizer: norm })
    .map((el) => el.closest("button"))
    .filter((b): b is HTMLButtonElement => !!b && !!b.closest(".ant-popover"));

describe("FwPage", () => {
  it("loads audit entries and tamperguard status on mount", async () => {
    render(<FwPage />);
    await waitFor(() => expect(screen.getByText("2026-12-07 10:00:00")).toBeTruthy());
    expect(screen.getByText("443")).toBeTruthy();
    expect(screen.getByText("放行")).toBeTruthy();
    await waitFor(() => expect(screen.getByText("watch")).toBeTruthy());
    expect(screen.getByText("/etc/nginx")).toBeTruthy();
    expect(screen.getByText("3")).toBeTruthy();
  });

  it("load failure shows error message", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/fw") return Promise.reject(new Error("conn refused"));
      return Promise.resolve({});
    });
    render(<FwPage />);
    await waitFor(() => expect(screen.getByText("加载失败：conn refused")).toBeTruthy());
  });

  it("dispatches allow rule after confirm", async () => {
    let ruleBody: { op?: string; port?: number; proto?: string } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/fw") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string; port?: number; proto?: string };
        if (body.op === "allow") {
          ruleBody = body;
          return { exit_code: 0, output: "{}", request_id: "r" };
        }
        return Promise.resolve(fwReply(body));
      }
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/tamperguard") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        return Promise.resolve(tgReply(body));
      }
      return Promise.resolve({});
    });
    render(<FwPage />);
    await waitFor(() => expect(screen.getByText("2026-12-07 10:00:00")).toBeTruthy());

    fireEvent.change(screen.getByLabelText("端口"), { target: { value: "8080" } });
    fireEvent.click(btns("下发")[0]!);
    const okBtn = await waitFor(() => {
      const b = popoverBtns("下发");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(okBtn);
    await waitFor(() => expect(screen.getByText("规则已下发")).toBeTruthy());
    await waitFor(() => {
      expect(ruleBody).toMatchObject({ op: "allow", port: 8080, proto: "tcp" });
    });
  });

  it("rollback sends rollback op after confirm", async () => {
    render(<FwPage />);
    await waitFor(() => expect(screen.getByText("2026-12-07 10:00:00")).toBeTruthy());
    fireEvent.click(btns("回滚上次")[0]!);
    const okBtn = await waitFor(() => {
      const b = popoverBtns("回滚");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(okBtn);
    await waitFor(() => expect(screen.getByText("已回滚")).toBeTruthy());
    await waitFor(() => {
      const rb = mockApi.mock.calls.find(
        (c) => c[0] === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/fw" &&
          String((c[1] as RequestInit | undefined)?.body ?? "").includes('"op":"rollback"')
      );
      expect(rb).toBeTruthy();
    });
  });

  it("rule dispatch failure (exit_code != 0) shows error", async () => {
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/fw") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "allow") {
          return Promise.resolve({ exit_code: 2, output: "ufw: command not found", request_id: "r" });
        }
        return Promise.resolve(fwReply(body));
      }
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/tamperguard") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        return Promise.resolve(tgReply(body));
      }
      return Promise.resolve({});
    });
    render(<FwPage />);
    await waitFor(() => expect(screen.getByText("2026-12-07 10:00:00")).toBeTruthy());

    fireEvent.change(screen.getByLabelText("端口"), { target: { value: "8080" } });
    fireEvent.click(btns("下发")[0]!);
    const okBtn = await waitFor(() => {
      const b = popoverBtns("下发");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(okBtn);
    await waitFor(() => expect(screen.getByText("操作失败：ufw: command not found")).toBeTruthy());
  });
});
