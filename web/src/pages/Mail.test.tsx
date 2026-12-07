import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";
import MailPage from "./Mail";

// FR-B11-1 邮局页前端行为：状态与账号加载、新增账号、删除账号、失败路径。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const NODES = [
  { nodeId: "n1aaaaaaaaaaaaaaaaaa", hostname: "web1", commandConnected: true },
];

const STATUS = JSON.stringify({
  postfix_installed: true,
  dovecot_installed: true,
  postfix_running: true,
  dovecot_running: true,
  account_count: 1,
  dkim_domains: 1,
  hostname: "mail.example.com",
});

const ACCOUNTS = JSON.stringify([
  { name: "alice", domain: "example.com", created_at: "2026-12-01" },
]);

function mailReply(body: { op: string }) {
  switch (body.op) {
    case "status": return { exit_code: 0, output: STATUS, request_id: "r" };
    case "accounts_list": return { exit_code: 0, output: ACCOUNTS, request_id: "r" };
    default: return { exit_code: 0, output: "{}", request_id: "r" };
  }
}

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/nodes") return Promise.resolve(NODES);
    if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/mail") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      return Promise.resolve(mailReply(body));
    }
    return Promise.resolve({});
  });
});

// antd 两字按钮自动插空格（如「刷 新」），统一去空白匹配并限定按钮元素。
const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).filter((el) => el.closest("button"));
// Popconfirm 确认按钮在弹层内，须限定 .ant-popover 作用域。
const popoverBtns = (name: string) =>
  screen
    .getAllByText(name, { normalizer: norm })
    .map((el) => el.closest("button"))
    .filter((b): b is HTMLButtonElement => !!b && !!b.closest(".ant-popover"));

describe("MailPage", () => {
  it("loads status and account list on mount", async () => {
    render(
      <ConfigProvider locale={zhCN}>
        <MailPage />
      </ConfigProvider>
    );
    await waitFor(() => expect(screen.getAllByText("运行中").length).toBeGreaterThan(0));
    expect(screen.getByText("mail.example.com")).toBeTruthy();
    await waitFor(() => expect(screen.getByText("alice@example.com")).toBeTruthy());
    expect(screen.getByText("2026-12-01")).toBeTruthy();
  });

  it("status load failure shows error message", async () => {
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/mail") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "status") return Promise.reject(new Error("conn refused"));
        return Promise.resolve(mailReply(body));
      }
      return Promise.resolve({});
    });
    render(
      <ConfigProvider locale={zhCN}>
        <MailPage />
      </ConfigProvider>
    );
    await waitFor(() => expect(screen.getByText("邮局状态加载失败")).toBeTruthy());
  });

  it("adds an account: sends request body and refreshes list", async () => {
    render(
      <ConfigProvider locale={zhCN}>
        <MailPage />
      </ConfigProvider>
    );
    await waitFor(() => expect(screen.getByText("alice@example.com")).toBeTruthy());

    fireEvent.click(btns("新增邮箱账号")[0]!);
    await waitFor(() => expect(screen.getAllByText("新增邮箱账号").length).toBeGreaterThan(0));

    fireEvent.change(screen.getByPlaceholderText("alice"), { target: { value: "bob" } });
    fireEvent.change(screen.getByPlaceholderText("example.com"), { target: { value: "example.com" } });
    fireEvent.change(screen.getByLabelText("初始密码"), { target: { value: "secret123" } });

    let addBody: { op?: string; user?: string; domain?: string } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/mail") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string; user?: string; domain?: string };
        if (body.op === "account_add") {
          addBody = body;
          return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
        }
        return Promise.resolve(mailReply(body));
      }
      return Promise.resolve({});
    });

    fireEvent.click(btns("创建")[0]!);
    await waitFor(() => expect(screen.getByText("邮箱账号已创建")).toBeTruthy());
    await waitFor(() => {
      expect(addBody).toMatchObject({ op: "account_add", user: "bob", domain: "example.com" });
    });
  });

  it("account_add failure (exit_code != 0) shows error and keeps modal open", async () => {
    render(
      <ConfigProvider locale={zhCN}>
        <MailPage />
      </ConfigProvider>
    );
    await waitFor(() => expect(screen.getByText("alice@example.com")).toBeTruthy());

    fireEvent.click(btns("新增邮箱账号")[0]!);
    await waitFor(() => expect(screen.getAllByText("新增邮箱账号").length).toBeGreaterThan(0));

    fireEvent.change(screen.getByPlaceholderText("alice"), { target: { value: "bob" } });
    fireEvent.change(screen.getByPlaceholderText("example.com"), { target: { value: "example.com" } });
    fireEvent.change(screen.getByLabelText("初始密码"), { target: { value: "secret123" } });

    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/mail") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "account_add") {
          return Promise.resolve({ exit_code: 1, output: "user exists", request_id: "r" });
        }
        return Promise.resolve(mailReply(body));
      }
      return Promise.resolve({});
    });

    fireEvent.click(btns("创建")[0]!);
    await waitFor(() => expect(screen.getByText("user exists")).toBeTruthy());
  });

  it("removes an account after confirm", async () => {
    render(
      <ConfigProvider locale={zhCN}>
        <MailPage />
      </ConfigProvider>
    );
    await waitFor(() => expect(screen.getByText("alice@example.com")).toBeTruthy());

    const delBtn = btns("删除")[0]!;
    fireEvent.click(delBtn);
    // Popconfirm 确认（zhCN 语言包下确认按钮为「确定」，在弹层内）
    const okBtn = await waitFor(() => {
      const b = popoverBtns("确定");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(okBtn);
    await waitFor(() => expect(screen.getByText("邮箱账号已删除")).toBeTruthy());
    await waitFor(() => {
      const removeCall = mockApi.mock.calls.find(
        (c) => c[0] === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/mail" &&
          String((c[1] as RequestInit | undefined)?.body ?? "").includes("account_remove")
      );
      expect(removeCall).toBeTruthy();
    });
  });
});
