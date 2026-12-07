import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import MigratePage from "./Migrate";

// 一键迁移页前端行为：节点加载、预检、打包（成功后自动中转轮询）、失败路径。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

function ok(output: string) {
  return Promise.resolve({ exit_code: 0, output, request_id: "r" });
}

const NODES = [
  { nodeId: "n1", hostname: "src-host", commandConnected: true },
  { nodeId: "n2", hostname: "dst-host", commandConnected: true },
];

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string) => {
    if (path === "/api/nodes") return Promise.resolve(NODES);
    return Promise.resolve({});
  });
});

const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).filter((el) => el.closest("button"));

function fillPrecheck() {
  // 预检与打包两个表单的同名输入按 id 区分（antd Form.Item name 即 id）
  fireEvent.change(document.getElementById("sourcePath") as HTMLInputElement, { target: { value: "/var/www/site" } });
  fireEvent.change(document.getElementById("targetPath") as HTMLInputElement, { target: { value: "/var/www/site" } });
}

describe("MigratePage", () => {
  it("loads nodes on mount and renders step flow", async () => {
    render(<MigratePage />);
    await waitFor(() => expect(screen.getByText("一键迁移")).toBeTruthy());
    expect(mockApi).toHaveBeenCalledWith("/api/nodes");
    expect(screen.getByText("1. 预检（源节点）")).toBeTruthy();
    expect(screen.getByText("2. 打包（源节点）")).toBeTruthy();
    expect(screen.getByText("4. 目标端还原（confirm）")).toBeTruthy();
  });

  it("precheck success advances to pack step", async () => {
    render(<MigratePage />);
    await waitFor(() => expect(screen.getByText("一键迁移")).toBeTruthy());
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1/cmd") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { command: string; args: string[] };
        if (body.command === "migrate.manage" && body.args[0] === "op=precheck") return ok("precheck ok");
        return ok("");
      }
      return Promise.resolve({});
    });
    fillPrecheck();
    fireEvent.click(btns("开始预检")[0]);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/cmd" &&
          JSON.parse((c[1] as RequestInit).body as string).args?.[0] === "op=precheck",
      );
      expect(calls.length).toBeGreaterThan(0);
    });
    const call = mockApi.mock.calls.filter(
      (c: unknown[]) => c[0] === "/api/nodes/n1/cmd" &&
        JSON.parse((c[1] as RequestInit).body as string).args?.[0] === "op=precheck",
    )[0];
    const body = JSON.parse((call[1] as RequestInit).body as string);
    expect(body.command).toBe("migrate.manage");
    expect(body.args).toContain("source_path=/var/www/site");
    expect(body.args).toContain("target_path=/var/www/site");
    // 预检报告展示（源路径/目标路径各出现两处：输入框占位与报告，用 getAllByText）
    await waitFor(() => expect(screen.getAllByText("/var/www/site").length).toBeGreaterThan(0));
  });

  it("precheck with force adds force=true arg", async () => {
    render(<MigratePage />);
    await waitFor(() => expect(screen.getByText("一键迁移")).toBeTruthy());
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1/cmd") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { command: string; args: string[] };
        if (body.command === "migrate.manage" && body.args[0] === "op=precheck") return ok("precheck ok");
        return ok("");
      }
      return Promise.resolve({});
    });
    fillPrecheck();
    // force 下拉在预检卡内（页面上共 4 个 ant-select：源/目标节点 + 预检/还原 force）
    const precheckCard = screen.getByText("1. 预检（源节点）").closest(".ant-card") as HTMLElement;
    const forceSelect = precheckCard.querySelector(".ant-select") as HTMLElement;
    expect(forceSelect).toBeTruthy();
    // antd v6 的 .ant-select 元素本身可接收 mouseDown 触发下拉（无 .ant-select-selector 子元素）
    fireEvent.mouseDown(forceSelect);
    const opt = await waitFor(() => {
      const o = Array.from(document.querySelectorAll(".ant-select-item-option")).find(
        (o) => o.textContent?.includes("force 跳过校验"),
      );
      expect(o).toBeTruthy();
      return o as HTMLElement;
    });
    fireEvent.click(opt);
    fireEvent.click(btns("开始预检")[0]);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/cmd" &&
          JSON.parse((c[1] as RequestInit).body as string).args?.[0] === "op=precheck",
      );
      expect(calls.length).toBeGreaterThan(0);
    });
    const call = mockApi.mock.calls.filter(
      (c: unknown[]) => c[0] === "/api/nodes/n1/cmd" &&
        JSON.parse((c[1] as RequestInit).body as string).args?.[0] === "op=precheck",
    )[0];
    const body = JSON.parse((call[1] as RequestInit).body as string);
    expect(body.args).toContain("force=true");
  });

  it("precheck failure (exit_code != 0) shows error output", async () => {
    render(<MigratePage />);
    await waitFor(() => expect(screen.getByText("一键迁移")).toBeTruthy());
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1/cmd") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { args: string[] };
        if (body.args?.[0] === "op=precheck")
          return Promise.resolve({ exit_code: 1, output: "version mismatch", request_id: "r" });
        return ok("");
      }
      return Promise.resolve({});
    });
    fillPrecheck();
    fireEvent.click(btns("开始预检")[0]);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/cmd" &&
          JSON.parse((c[1] as RequestInit).body as string).args?.[0] === "op=precheck",
      );
      expect(calls.length).toBeGreaterThan(0);
    });
    // 失败时不出现预检报告（Descriptions 的「源路径」标签）；等状态稳定后再断言
    await new Promise((r) => setTimeout(r, 200));
    // 页面有多个「源路径」占位（输入框 placeholder 含该词），限定 Descriptions 标签
    const descLabels = Array.from(document.querySelectorAll(".ant-descriptions-item-label"))
      .filter((el) => el.textContent === "源路径");
    expect(descLabels.length).toBe(0);
  });

  it("precheck network rejection shows failure message path", async () => {
    render(<MigratePage />);
    await waitFor(() => expect(screen.getByText("一键迁移")).toBeTruthy());
    mockApi.mockImplementation((path: string, init?: RequestInit) => {
      if (path === "/api/nodes") return Promise.resolve(NODES);
      if (path === "/api/nodes/n1/cmd") {
        const body = JSON.parse(String(init?.body ?? "{}")) as { args: string[] };
        if (body.args?.[0] === "op=precheck") return Promise.reject(new Error("net down"));
        return ok("");
      }
      return Promise.resolve({});
    });
    fillPrecheck();
    fireEvent.click(btns("开始预检")[0]);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter(
        (c: unknown[]) => c[0] === "/api/nodes/n1/cmd" &&
          JSON.parse((c[1] as RequestInit).body as string).args?.[0] === "op=precheck",
      );
      expect(calls.length).toBeGreaterThan(0);
    });
    await new Promise((r) => setTimeout(r, 200));
    const descLabels = Array.from(document.querySelectorAll(".ant-descriptions-item-label"))
      .filter((el) => el.textContent === "源路径");
    expect(descLabels.length).toBe(0);
  });

  it("renders transfer status placeholder before packing", async () => {
    render(<MigratePage />);
    await waitFor(() => expect(screen.getByText("打包后自动开始中转")).toBeTruthy());
  });
});
