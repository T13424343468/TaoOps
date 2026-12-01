import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import DbReplicaPage from "./DbReplica";

// 主从复制页错误提示：被控端返回空 output 时不得渲染空文案 toast（走兜底文案）。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

afterEach(cleanup);

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation((path: string) => {
    if (path === "/api/nodes") {
      return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
    }
    // replica_status：未配置复制，页面正常渲染。
    if (path.endsWith("/db")) {
      return Promise.resolve({ exit_code: 0, output: JSON.stringify({ configured: false }), request_id: "r" });
    }
    if (path.endsWith("/db/grants")) {
      return Promise.resolve({ exit_code: 0, output: "[]", request_id: "r" });
    }
    return Promise.resolve({});
  });
});

describe("DbReplica 错误提示兜底", () => {
  it("被控端返回空 output 的失败操作时，toast 显示兜底文案而非空白", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path === "/api/nodes") {
        return Promise.resolve([{ nodeId: "n1", hostname: "h1", commandConnected: true }]);
      }
      if (path.endsWith("/db")) {
        return Promise.resolve({ exit_code: 0, output: JSON.stringify({ configured: false }), request_id: "r" });
      }
      if (path.endsWith("/db/grants")) {
        // 模拟被控端失败且无输出：exit_code 非 0、output 为空。
        return Promise.resolve({ exit_code: 1, output: "", request_id: "r" });
      }
      return Promise.resolve({});
    });
    render(<DbReplicaPage />);
    await waitFor(() => expect(screen.getByText("主从复制")).toBeTruthy());
    // 填从库地址后点「创建账号」，走 grantOp 失败路径。
    fireEvent.change(screen.getByPlaceholderText("从库地址（如 10.0.0.22）"), { target: { value: "10.0.0.22" } });
    fireEvent.click(screen.getByRole("button", { name: /创\s*建\s*账\s*号|创建账号/ }));
    await waitFor(() =>
      expect(screen.getByText("操作失败：被控端未返回错误信息")).toBeTruthy(),
    );
  });
});
