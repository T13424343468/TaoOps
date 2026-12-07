import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import { Modal } from "antd";
import K8sPage from "./K8s";

// 穷极补充测试覆盖度（老板令 2026-12-07）：K8s 页集群加载、集群数据五路并发、
// 工作负载操作（扩缩容/重启/进度）、Pod 日志、删除集群与失败路径。
// 注意：工作负载/Pod/事件在 antd Tabs 内懒挂载，须先点页签。
vi.mock("../api/client", () => ({
  api: vi.fn(),
}));

import { api } from "../api/client";
const mockApi = api as unknown as ReturnType<typeof vi.fn>;

const CLUSTERS = [{ name: "prod", server: "https://k8s:6443", version: "v1.29", added_ms: 1 }];
const NODES = [{ name: "node-1", status: "Ready", version: "v1.29.1", cpuCores: 4, memory: "8Gi", pods: 12 }];
const WORKLOADS = [{ kind: "Deployment", name: "web", namespace: "default", ready: 3, desired: 3, image: "nginx:1.25", ageMs: 86400000 }];
const PODS = [{ name: "web-abc", namespace: "default", node: "node-1", phase: "Running", restarts: 0, ready: true, ageMs: 86400000, reason: null }];
const EVENTS = [{ namespace: "default", type: "Normal", reason: "Scheduled", object: "web-abc", message: "ok", lastTsMs: 1 }];
const TEMPLATES = [{ id: "nginx", name: "nginx", arch: "x86_64", kind: "app" }];

function clusterReply(url: string, init?: RequestInit) {
  if (url === "/api/k8s/clusters") {
    if (init?.method === "POST") return Promise.resolve({});
    return Promise.resolve(CLUSTERS);
  }
  if (url.startsWith("/api/k8s/prod/nodes")) return Promise.resolve(NODES);
  if (url.startsWith("/api/k8s/prod/workloads")) return Promise.resolve(WORKLOADS);
  if (url.startsWith("/api/k8s/prod/pods")) return Promise.resolve(PODS);
  if (url.startsWith("/api/k8s/prod/events")) return Promise.resolve(EVENTS);
  if (url.startsWith("/api/k8s/prod/metrics")) return Promise.reject(new Error("metrics-server 未装"));
  if (url.startsWith("/api/k8s/prod/ops")) {
    const body = JSON.parse(String(init?.body ?? "{}")) as { op: string };
    if (body.op === "templates") return Promise.resolve(TEMPLATES);
    if (body.op === "rollout_status")
      return Promise.resolve({ name: "web", desired: 3, updated: 3, available: 3, complete: true, message: null });
    return Promise.resolve({});
  }
  if (url.includes("/logs?")) return Promise.resolve("log line 1\nlog line 2");
  return Promise.resolve({});
}

afterEach(async () => {
  cleanup();
  Modal.destroyAll(); // 清理静态 Modal.confirm 残留
  // React 19 延迟提交回调会读取 window.event（react-dom-client scheduleCallback）；
  // 若残任务留到 jsdom 环境拆除后执行，抛 ReferenceError: window is not defined，
  // vitest 计为 unhandled error 致退出码 1（CI full-test run 47859518501 实证 4 次，
  // 151/151 用例仍全过）。在环境仍存活时排空调度器残任务。
  for (let i = 0; i < 6; i++) {
    // setTimeout 让出事件循环，调度器经 setImmediate 入队的残任务在 check 阶段执行
    await new Promise<void>((resolve) => setTimeout(resolve, 0));
  }
});

beforeEach(() => {
  mockApi.mockReset();
  mockApi.mockImplementation(clusterReply);
});

const norm = (s: string) => s.replace(/\s+/g, "");
const btns = (name: string) =>
  screen.getAllByText(name, { normalizer: norm }).map((el) => el.closest("button")).filter((b): b is HTMLButtonElement => !!b);
// Modal.confirm 渲染在 body 弹层；静态方法默认 en locale（OK），okText 显式指定除外。
const modalBtns = (name: string) =>
  screen
    .getAllByText(name, { normalizer: norm })
    .map((el) => el.closest("button"))
    .filter((b): b is HTMLButtonElement => !!b && !!b.closest(".ant-modal"));
const confirmModalOk = async () => {
  return waitFor(() => {
    // 静态弹窗可能残留多个，取最后一个（最新弹窗）的确认按钮。
    const b = modalBtns("OK").length ? modalBtns("OK") : modalBtns("确定");
    expect(b.length).toBeGreaterThan(0);
    return b[b.length - 1]!;
  });
};

async function openTab(label: string) {
  fireEvent.click(screen.getAllByText(label)[0]!);
  await waitFor(() => expect(screen.getAllByText(label).length).toBeGreaterThan(0));
}

describe("K8sPage", () => {
  it("loads clusters and node data on mount", async () => {
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText("prod")).toBeTruthy());
    expect(screen.getByText("https://k8s:6443")).toBeTruthy();
    // 默认激活「节点」页签
    await waitFor(() => expect(screen.getByText("node-1")).toBeTruthy());
    expect(screen.getByText("Ready")).toBeTruthy();
  });

  it("shows error message when cluster list fails", async () => {
    mockApi.mockImplementation(() => Promise.reject(new Error("down")));
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText(/集群列表加载失败/)).toBeTruthy());
  });

  it("shows error message when cluster data fails", async () => {
    mockApi.mockImplementation((url: string) => {
      if (url === "/api/k8s/clusters") return Promise.resolve(CLUSTERS);
      return Promise.reject(new Error("api down"));
    });
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText(/集群数据加载失败/)).toBeTruthy());
  });

  it("scale submits scale op after confirm", async () => {
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText("node-1")).toBeTruthy());
    await openTab("工作负载");
    await waitFor(() => expect(screen.getByText("web")).toBeTruthy());

    fireEvent.click(btns("扩缩容")[0]!);
    await waitFor(() => expect(screen.getAllByText("调整 web 副本数").length).toBeGreaterThan(0));
    const ok = await confirmModalOk();
    fireEvent.click(ok);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter((c) => String(c[0]).endsWith("/ops") && c[1]?.method === "POST");
      const bodies = calls.map((c) => JSON.parse(String(c[1].body)) as { op: string });
      expect(bodies.some((b) => b.op === "scale")).toBe(true);
    });
  });

  it("restart submits restart op after confirm", async () => {
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText("node-1")).toBeTruthy());
    await openTab("工作负载");
    await waitFor(() => expect(screen.getByText("web")).toBeTruthy());

    fireEvent.click(btns("重启")[0]!);
    await waitFor(() => expect(screen.getAllByText("滚动重启 web？").length).toBeGreaterThan(0));
    const ok = await confirmModalOk();
    fireEvent.click(ok);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter((c) => String(c[0]).endsWith("/ops") && c[1]?.method === "POST");
      const bodies = calls.map((c) => JSON.parse(String(c[1].body)) as { op: string });
      expect(bodies.some((b) => b.op === "restart")).toBe(true);
    });
  });

  it("checkRollout shows rollout info", async () => {
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText("node-1")).toBeTruthy());
    await openTab("工作负载");
    await waitFor(() => expect(screen.getByText("web")).toBeTruthy());

    fireEvent.click(btns("进度")[0]!);
    await waitFor(() => expect(screen.getByText(/滚动更新进度：web/)).toBeTruthy());
  });

  it("viewLogs fetches and shows pod logs", async () => {
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText("node-1")).toBeTruthy());
    await openTab("Pod");
    await waitFor(() => expect(screen.getByText("web-abc")).toBeTruthy());

    fireEvent.click(btns("日志")[0]!);
    await waitFor(() => expect(screen.getByText(/log line 1/)).toBeTruthy());
  });

  it("removeCluster deletes with confirm", async () => {
    render(<K8sPage />);
    await waitFor(() => expect(screen.getByText("prod")).toBeTruthy());

    fireEvent.click(btns("删除")[0]!);
    await waitFor(() => expect(screen.getAllByText("删除集群 prod？").length).toBeGreaterThan(0));
    // okText 显式为「删除」，两字按钮渲染为「删 除」
    const ok = await waitFor(() => {
      const b = modalBtns("删除");
      expect(b.length).toBeGreaterThan(0);
      return b[0]!;
    });
    fireEvent.click(ok);
    await waitFor(() => {
      const calls = mockApi.mock.calls.filter((c) => String(c[0]).includes("/api/k8s/clusters/") && c[1]?.method === "DELETE");
      expect(calls.length).toBe(1);
      expect(String(calls[0][0])).toContain("confirm=true");
    });
  });
});
