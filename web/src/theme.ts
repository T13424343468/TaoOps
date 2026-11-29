// 主题定制（FR-B10-3）：主题色 + 暗色模式。
// 真源在后端 /api/themes（落盘 theme.json）；localStorage 缓存最近值，
// 刷新时先以缓存即时套用、登录后再与后端对齐（后端为准）。
import { createContext, useContext } from "react";
import { api } from "./api/client";

export interface ThemeSettings {
  theme_color: string;
  dark_mode: boolean;
}

export const DEFAULT_THEME: ThemeSettings = { theme_color: "#1677ff", dark_mode: true };

const LS_KEY = "taoops_theme";

export function loadLocalTheme(): ThemeSettings {
  try {
    const raw = localStorage.getItem(LS_KEY);
    if (!raw) return { ...DEFAULT_THEME };
    const parsed = JSON.parse(raw) as Partial<ThemeSettings>;
    return {
      theme_color: typeof parsed.theme_color === "string" ? parsed.theme_color : DEFAULT_THEME.theme_color,
      dark_mode: typeof parsed.dark_mode === "boolean" ? parsed.dark_mode : DEFAULT_THEME.dark_mode,
    };
  } catch {
    return { ...DEFAULT_THEME };
  }
}

export function saveLocalTheme(t: ThemeSettings): void {
  localStorage.setItem(LS_KEY, JSON.stringify(t));
}

/** 登录后与后端对齐（后端为真源）；失败时保留本地缓存。 */
export async function fetchServerTheme(): Promise<ThemeSettings> {
  const t = await api<ThemeSettings>("/api/themes");
  saveLocalTheme(t);
  return t;
}

export async function saveServerTheme(t: ThemeSettings): Promise<ThemeSettings> {
  const saved = await api<ThemeSettings>("/api/themes", { method: "PUT", body: JSON.stringify(t) });
  saveLocalTheme(saved);
  return saved;
}

/** #rrggbb 校验（与后端口径一致）。 */
export function isValidHexColor(c: string): boolean {
  return /^#[0-9a-fA-F]{6}$/.test(c);
}

// 主题上下文：dash 设置入口（FR-B10-3）读写，Root 统一套用到 ConfigProvider。
// 独立文件避免 main↔App 循环引用。
export const ThemeContext = createContext<{ theme: ThemeSettings; setTheme: (t: ThemeSettings) => void }>({
  theme: DEFAULT_THEME,
  setTheme: () => {},
});
export function useTheme() {
  return useContext(ThemeContext);
}
