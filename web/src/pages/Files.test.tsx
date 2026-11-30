import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import FilesPage from "./Files";

// FR-B4-1/B4-2 前端行为：上传/下载/回收站入口在位，回收站列表解析与操作触发。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

function ok(output: string) {
  return Promise.resolve({ exit_code: 0, output, request_id: "r" });
}

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  // /api/nodes -> one node; files.manage op=list -> empty dir
  mockApi.mockImplementation((path: string) => {
    if (path === "/api/nodes") {
      return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
    }
    if (path.includes("/cmd")) {
      return ok('{"entries":[]}');
    }
    return Promise.resolve({});
  });
});

describe("FilesPage FR-B4 extensions", () => {
  it("renders upload and trash entries", async () => {
    render(<FilesPage />);
    await waitFor(() => expect(screen.getByText("上传")).toBeTruthy());
    expect(screen.getByText("回收站")).toBeTruthy();
  });

  it("opens trash drawer and parses trash_list items", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") {
        return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
      }
      if (path.includes("/files/trash")) {
        return ok('{"items":[{"id":"x.1","original_path":"/a.txt","name":"a.txt","is_dir":false,"size":3,"deleted_at":1700000000}]}');
      }
      if (path.includes("/cmd")) {
        return ok('{"entries":[]}');
      }
      return Promise.resolve({});
    });
    render(<FilesPage />);
    // 等首次目录加载完成（setEntries 落定后按钮节点才稳定，过早点击会落在失效节点上）
    await waitFor(() => expect(screen.getAllByText("目录为空或加载失败").length).toBeGreaterThan(0));
    fireEvent.click(screen.getAllByRole("button", { name: /回收站/ })[0]);
    await waitFor(() => expect(screen.getByText("a.txt")).toBeTruthy(), { timeout: 5000 });
    expect(screen.getByText("/a.txt")).toBeTruthy();
    // antd 按钮对两个汉字自动插空格（恢 复），用弹性匹配；多处出现时取数组断言
    expect(screen.getAllByText(/恢\s*复/).length).toBeGreaterThan(0);
    expect(screen.getAllByText("彻底删除").length).toBeGreaterThan(0);
  });

  it("shows empty trash placeholder", async () => {
    render(<FilesPage />);
    await waitFor(() => expect(screen.getAllByText("目录为空或加载失败").length).toBeGreaterThan(0));
    fireEvent.click(screen.getAllByRole("button", { name: /回收站/ })[0]);
    await waitFor(() => expect(screen.getByText("回收站为空")).toBeTruthy(), { timeout: 5000 });
  });

  it("opens search drawer, runs search and renders hits", async () => {
    mockApi.mockImplementation((path: string, init?: { body?: string }) => {
      if (path === "/api/nodes") {
        return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
      }
      if (path.includes("/files/search")) {
        // 校验请求体透传 root 与关键字
        const body = JSON.parse(init?.body ?? "{}");
        expect(body.root).toBe("/");
        expect(body.name).toBe("report");
        return ok('{"hits":[{"path":"docs/report.txt","kind":"name"}],"truncated":false}');
      }
      if (path.includes("/cmd")) {
        return ok('{"entries":[]}');
      }
      return Promise.resolve({});
    });
    render(<FilesPage />);
    await waitFor(() => expect(screen.getAllByText("目录为空或加载失败").length).toBeGreaterThan(0));
    fireEvent.click(screen.getAllByRole("button", { name: /搜\s*索/ })[0]);
    await waitFor(() => expect(screen.getByPlaceholderText("文件名关键字（可空）")).toBeTruthy(), { timeout: 5000 });
    fireEvent.change(screen.getByPlaceholderText("文件名关键字（可空）"), { target: { value: "report" } });
    fireEvent.click(screen.getAllByRole("button", { name: /^搜\s*索$/ }).at(-1)!);
    await waitFor(() => expect(screen.getByText("docs/report.txt")).toBeTruthy(), { timeout: 5000 });
  });

  it("shows truncation warning when search hits cap", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") {
        return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
      }
      if (path.includes("/files/search")) {
        return ok('{"hits":[],"truncated":true}');
      }
      if (path.includes("/cmd")) {
        return ok('{"entries":[]}');
      }
      return Promise.resolve({});
    });
    render(<FilesPage />);
    await waitFor(() => expect(screen.getAllByText("目录为空或加载失败").length).toBeGreaterThan(0));
    fireEvent.click(screen.getAllByRole("button", { name: /搜\s*索/ })[0]);
    await waitFor(() => expect(screen.getByPlaceholderText("内容关键字（可空）")).toBeTruthy(), { timeout: 5000 });
    fireEvent.change(screen.getByPlaceholderText("内容关键字（可空）"), { target: { value: "needle" } });
    fireEvent.click(screen.getAllByRole("button", { name: /^搜\s*索$/ }).at(-1)!);
    await waitFor(() => expect(screen.getByText(/结果已按上限 500 条截断/)).toBeTruthy(), { timeout: 5000 });
  });

  it("opens share drawer and renders share list", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") {
        return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
      }
      if (path.includes("/files/share")) {
        return ok('{"shares":[{"id":"s1","path":"/a.txt","expires_at":1799999999,"created_at":1700000000,"revoked":false}]}');
      }
      if (path.includes("/cmd")) {
        return ok('{"entries":[]}');
      }
      return Promise.resolve({});
    });
    render(<FilesPage />);
    await waitFor(() => expect(screen.getAllByText("目录为空或加载失败").length).toBeGreaterThan(0));
    fireEvent.click(screen.getAllByRole("button", { name: /外链分享/ })[0]);
    await waitFor(() => expect(screen.getByText("/a.txt")).toBeTruthy(), { timeout: 5000 });
    expect(screen.getByText("有效")).toBeTruthy();
  });

  it("renders markdown preview with XSS-safe escaping", async () => {
    // renderMarkdownSafe 纯函数行为：转义 raw HTML，还原白名单标签
    const { renderMarkdownSafe } = await import("./Files");
    const out = renderMarkdownSafe('# Title\n<script>alert(1)</script>\n**bold** and `code`');
    expect(out).toContain("<h1>Title</h1>");
    expect(out).toContain("&lt;script&gt;");
    expect(out).not.toContain("<script>");
    expect(out).toContain("<strong>bold</strong>");
    expect(out).toContain("<code>code</code>");
  });
});
