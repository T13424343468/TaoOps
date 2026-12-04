import { renderHook } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useRefreshOnTabActivate } from "./useRefreshOnTabActivate";

// 同型隐患修复（老板令 2026-12-04「必须修」）：页签切回重拉钩子行为锁定。
function fireActivate(path: string) {
  window.dispatchEvent(new CustomEvent<string>("taoops_tab_activated", { detail: path }));
}

describe("useRefreshOnTabActivate", () => {
  it("本页页签激活时触发重拉", () => {
    const refresh = vi.fn();
    renderHook(() => useRefreshOnTabActivate("/nodes", refresh));
    fireActivate("/nodes");
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it("他页页签激活不触发", () => {
    const refresh = vi.fn();
    renderHook(() => useRefreshOnTabActivate("/nodes", refresh));
    fireActivate("/dash");
    expect(refresh).not.toHaveBeenCalled();
  });

  it("支持多路径页面", () => {
    const refresh = vi.fn();
    renderHook(() => useRefreshOnTabActivate(["/a", "/b"], refresh));
    fireActivate("/b");
    expect(refresh).toHaveBeenCalledTimes(1);
    fireActivate("/c");
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it("卸载后不再监听", () => {
    const refresh = vi.fn();
    const { unmount } = renderHook(() => useRefreshOnTabActivate("/nodes", refresh));
    unmount();
    fireActivate("/nodes");
    expect(refresh).not.toHaveBeenCalled();
  });
});
