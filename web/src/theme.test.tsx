// 主题定制（FR-B10-3）：本地缓存回读/默认值、#rrggbb 校验、服务端对齐与保存。
import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { DEFAULT_THEME, fetchServerTheme, isValidHexColor, loadLocalTheme, saveLocalTheme, saveServerTheme } from "./theme";

describe("theme helpers", () => {
  beforeEach(() => {
    localStorage.clear();
    vi.restoreAllMocks();
  });
  afterEach(() => vi.restoreAllMocks());

  it("loadLocalTheme returns defaults when nothing stored", () => {
    expect(loadLocalTheme()).toEqual(DEFAULT_THEME);
  });

  it("saveLocalTheme round-trips and loadLocalTheme tolerates garbage", () => {
    saveLocalTheme({ theme_color: "#00b96b", dark_mode: false });
    expect(loadLocalTheme()).toEqual({ theme_color: "#00b96b", dark_mode: false });
    localStorage.setItem("taoops_theme", "{not json");
    expect(loadLocalTheme()).toEqual(DEFAULT_THEME);
    localStorage.setItem("taoops_theme", JSON.stringify({ theme_color: 42 }));
    expect(loadLocalTheme()).toEqual(DEFAULT_THEME);
  });

  it("isValidHexColor matches backend #rrggbb rule", () => {
    expect(isValidHexColor("#1677ff")).toBe(true);
    expect(isValidHexColor("#FF00AA")).toBe(true);
    expect(isValidHexColor("1677ff")).toBe(false);
    expect(isValidHexColor("#00b96")).toBe(false);
    expect(isValidHexColor("#00b96g")).toBe(false);
  });

  it("fetchServerTheme aligns local cache with backend", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(
      JSON.stringify({ theme_color: "#722ed1", dark_mode: false }),
      { status: 200, headers: { "content-type": "application/json" } }));
    const t = await fetchServerTheme();
    expect(t).toEqual({ theme_color: "#722ed1", dark_mode: false });
    expect(loadLocalTheme()).toEqual(t);
  });

  it("saveServerTheme PUTs and persists the response", async () => {
    const put = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(
      JSON.stringify({ theme_color: "#00b96b", dark_mode: true }),
      { status: 200, headers: { "content-type": "application/json" } }));
    const saved = await saveServerTheme({ theme_color: "#00b96b", dark_mode: true });
    expect(saved).toEqual({ theme_color: "#00b96b", dark_mode: true });
    expect(put.mock.calls[0][0]).toBe("/api/themes");
    expect(loadLocalTheme()).toEqual(saved);
  });

  it("saveServerTheme surfaces backend validation errors", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(
      JSON.stringify({ error: "theme_color 须为 #rrggbb 六位十六进制" }),
      { status: 400, headers: { "content-type": "application/json" } }));
    await expect(saveServerTheme({ theme_color: "bad", dark_mode: true })).rejects.toThrow("#rrggbb");
  });
});
