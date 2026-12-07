import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import { ConfigProvider } from "antd";
import zhCN from "antd/locale/zh_CN";
import DbPage from "./Db";

// 数据库页前端行为：phpMyAdmin 状态/部署/单点跳转、备份清单、
// 建库/删库/备份请求体、还原目标库名缺失兜底、引擎切换卡片。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const NODES = [
  { nodeId: "n1aaaaaaaaaaaaaaaaaa", hostname: "web1", commandConnected: true },
];

const PMA_INSTALLED = JSON.stringify({
  installed: true,
  healthy: true,
  version: "5.2.1",
  install_dir: "/opt/pma",
  web_path: "/pma",
  port: 8080,
  deployed_at: "2026-12-01",
});

const PMA_ENTRY = JSON.stringify({
  url: "http://web1:8080/pma",
  web_path: "/pma",
  port: 8080,
  token: "tok-abc123",
  expires_at: "2026-12-07T23:00:00Z",
});

const BACKUPS = JSON.stringify(["/var/backups/db/app_prod_20261207.sql.gz"]);

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string, init?: RequestInit) => {
    if (path === "/api/nodes") return Promise.resolve(NODES);
    if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/pma") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      if (body.op === "pma_status") return Promise.resolve({ exit_code: 0, output: PMA_INSTALLED, request_id: "r" });
      return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
    }
    if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/ops") {
      const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
      if (body.op === "backups") return Promise.resolve({ exit_code: 0, output: BACKUPS, request_id: "r" });
      return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
    }
    return Promise.resolve({});
  });
});

const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).map((el) => el.closest("button")).filter((b): b is HTMLButtonElement => !!b);
// Popconfirm 确认按钮在弹层内。
const popoverBtns = (name: string) =>
  screen
    .getAllByText(name, { normalizer: norm })
    .map((el) => el.closest("button"))
    .filter((b): b is HTMLButtonElement => !!b && !!b.closest(".ant-popover"));

function ui(node: React.ReactElement) {
  return render(<ConfigProvider locale={zhCN}>{node}</ConfigProvider>);
}

describe("DbPage", () => {
  it("loads pma status and backup list on mount", async () => {
    ui(<DbPage />);
    await waitFor(() => expect(screen.getByText(/运行中 v5\.2\.1/)).toBeTruthy());
    expect(screen.getByText("/opt/pma")).toBeTruthy();
    expect(screen.getByText("/pma")).toBeTruthy();
    await waitFor(() => expect(screen.getByText(/app_prod_20261207\.sql\.gz/)).toBeTruthy());
  });

  it("creates a database with typed name", async () => {
    let createBody: { op?: string; name?: string; engine?: string } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/pma") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "pma_status") return Promise.resolve({ exit_code: 0, output: PMA_INSTALLED, request_id: "r" });
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/ops") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "backups") return Promise.resolve({ exit_code: 0, output: BACKUPS, request_id: "r" });
        if (body.op === "create") {
          createBody = body;
          return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
        }
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<DbPage />);
    await waitFor(() => expect(screen.getByText(/app_prod_20261207\.sql\.gz/)).toBeTruthy());

    fireEvent.change(screen.getByPlaceholderText("如 app_prod"), { target: { value: "shop" } });
    fireEvent.click(btns("建库")[0]!);
    await waitFor(() => expect(screen.getByText("建库完成")).toBeTruthy());
    await waitFor(() => expect(createBody).toMatchObject({ op: "create", name: "shop", engine: "mysql" }));
  });

  it("drops a database after Popconfirm", async () => {
    let dropBody: { op?: string; name?: string } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/pma") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "pma_status") return Promise.resolve({ exit_code: 0, output: PMA_INSTALLED, request_id: "r" });
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/ops") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "backups") return Promise.resolve({ exit_code: 0, output: BACKUPS, request_id: "r" });
        if (body.op === "drop") {
          dropBody = body;
          return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
        }
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<DbPage />);
    await waitFor(() => expect(screen.getByText(/app_prod_20261207\.sql\.gz/)).toBeTruthy());

    fireEvent.change(screen.getByPlaceholderText("如 app_prod"), { target: { value: "legacy" } });
    fireEvent.click(btns("删库")[0]!);
    const okBtn = await waitFor(() => {
      const b = popoverBtns("确定");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(okBtn);
    await waitFor(() => expect(screen.getByText("删库完成")).toBeTruthy());
    await waitFor(() => expect(dropBody).toMatchObject({ op: "drop", name: "legacy" }));
  });

  it("restore without target name shows guidance error (restoreName 字段无录入入口)", async () => {
    ui(<DbPage />);
    await waitFor(() => expect(screen.getByText(/app_prod_20261207\.sql\.gz/)).toBeTruthy());

    fireEvent.click(btns("还原")[0]!);
    const okBtn = await waitFor(() => {
      const b = popoverBtns("确定");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(okBtn);
    await waitFor(() => expect(screen.getByText("请先在下方填写还原目标库名")).toBeTruthy());
  });

  it("opens pma entry modal with url and token", async () => {
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/pma") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "pma_status") return Promise.resolve({ exit_code: 0, output: PMA_INSTALLED, request_id: "r" });
        if (body.op === "pma_entry") return Promise.resolve({ exit_code: 0, output: PMA_ENTRY, request_id: "r" });
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/ops") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "backups") return Promise.resolve({ exit_code: 0, output: BACKUPS, request_id: "r" });
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<DbPage />);
    await waitFor(() => expect(screen.getByText(/运行中 v5\.2\.1/)).toBeTruthy());

    fireEvent.click(btns("单点跳转")[0]!);
    await waitFor(() => expect(screen.getByText("phpMyAdmin 单点跳转")).toBeTruthy());
    expect(screen.getByText("http://web1:8080/pma")).toBeTruthy();
    expect(screen.getByText("tok-abc123")).toBeTruthy();
  });

  it("deploys pma from release dir when not installed", async () => {
    const PMA_ABSENT = JSON.stringify({ installed: false });
    let deployBody: { op?: string; source?: string; version?: string } | null = null;
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/pma") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "pma_status") return Promise.resolve({ exit_code: 0, output: PMA_ABSENT, request_id: "r" });
        if (body.op === "pma_deploy") {
          deployBody = body;
          return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
        }
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      if (path === "/api/nodes/n1aaaaaaaaaaaaaaaaaa/db/ops") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
        if (body.op === "backups") return Promise.resolve({ exit_code: 0, output: BACKUPS, request_id: "r" });
        return Promise.resolve({ exit_code: 0, output: "{}", request_id: "r" });
      }
      return Promise.resolve({});
    });
    ui(<DbPage />);
    await waitFor(() => expect(screen.getByPlaceholderText(/\/opt\/releases/)).toBeTruthy());

    fireEvent.change(screen.getByPlaceholderText(/\/opt\/releases/), { target: { value: "/opt/releases/phpMyAdmin-5.2.1" } });
    fireEvent.click(btns("部署")[0]!);
    await waitFor(() => expect(screen.getByText("phpMyAdmin 部署完成")).toBeTruthy());
    await waitFor(() =>
      expect(deployBody).toMatchObject({ op: "pma_deploy", source: "/opt/releases/phpMyAdmin-5.2.1" })
    );
  });

  it("switching engine to sqlite shows integrity card and mysql shows binlog card", async () => {
    ui(<DbPage />);
    await waitFor(() => expect(screen.getByText("增量备份（binlog）")).toBeTruthy());
    expect(screen.getByText("数据库配额")).toBeTruthy();

    // 切引擎：打开引擎下拉选择 SQLite
    const engineCombo = screen.getAllByText("MySQL")[0]!;
    fireEvent.mouseDown(engineCombo);
    const opt = await waitFor(() => {
      const o = screen.getAllByText("SQLite").filter((el) => !!el.closest(".ant-select-dropdown"));
      expect(o.length).toBeGreaterThan(0);
      return o[0]!;
    });
    fireEvent.click(opt);
    await waitFor(() => expect(screen.getByText("SQLite 完整性检查")).toBeTruthy());
  });
});
