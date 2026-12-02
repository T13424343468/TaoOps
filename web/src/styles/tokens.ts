import type { CSSProperties } from "react";
// TaoOps 瓷釉令牌层（总线制度 tao-design-standard v3.1 落地）。
// 二.1 语义令牌机制：色彩不写死，全走语义令牌；二.2 禁内联 hex（终端黑底绿字等终端语义色除外，
// 见 styles/tokens.ts 终端区登记豁免）；三.2 间距 4/8 网格常量化；三.1 字号档位固定。

// ---- 间距（三.2：4 的倍数，基准常量多处共用，禁散写） ----
export const SPACE = {
  xs: 4,
  sm: 8,
  md: 12,
  lg: 16,
  xl: 24,
  xxl: 32,
} as const;

// ---- 字号档位（三.1：页头 > 小标题 > 正文 > 辅助说明，固定四档不新增） ----
export const FONT = {
  page: 20,   // 页头
  title: 16,  // 小标题/卡片题
  body: 14,   // 正文（antd 默认）
  assist: 12, // 辅助说明
} as const;

// ---- 语义令牌（二.1）：浅色（水墨口径：底色/卡片纯白，二.5）与深色（墨白）各自成立（一.3）。 ----
export interface SemanticTokens {
  paper: string;   // 页面底
  card: string;    // 卡片底
  ink: string;     // 主文字
  ink2: string;    // 次级文字
  ink3: string;    // 辅助文字
  accent: string;  // 强调（主按钮/选中）
  deep: string;    // 深强调（hover/深一档）
  line: string;    // 分隔线
  warn: string;    // 警示
  warnBg: string;  // 警示底
  good: string;    // 正面
  goodBg: string;  // 正面底
}

// 水墨（浅）：纯白底 + 暗包边沉投影（一.2 瓷釉公式）。
export const LIGHT_TOKENS: SemanticTokens = {
  paper: "#FFFFFF",
  card: "#FFFFFF",
  ink: "#1F2328",
  ink2: "#4B5563",
  ink3: "#8A929C",
  accent: "#1677FF",
  deep: "#0958D9",
  line: "#E5E8EC",
  warn: "#B96A4B",
  warnBg: "#FBF1EC",
  good: "#3E7D5B",
  goodBg: "#EEF5F0",
};

// 墨白（深）：底色分层成立，强调色深一档作大面积底、亮色只作点缀（二.4）。
export const DARK_TOKENS: SemanticTokens = {
  paper: "#14171C",
  card: "#1D2128",
  ink: "#E6E9ED",
  ink2: "#A8B0BA",
  ink3: "#6E7784",
  accent: "#3D89D6",
  deep: "#5FA1F0",
  line: "#2C323B",
  warn: "#D08A6C",
  warnBg: "#2A211C",
  good: "#6FAE8D",
  goodBg: "#1C2A23",
};

// 终端语义色（豁免登记，二.3：终端黑底绿字是终端行业语义，不随主题）：
// pages/Docker.tsx、pages/Term.tsx、pages/ModulePage.tsx 的 pre 终端输出区
// #000/#0f0/#111/#222/#ddd/#6f9 —— 终端语义色，登记豁免。
export const TERMINAL_EXEMPT = ["#000", "#0f0", "#111", "#222", "#ddd", "#6f9"];

// 瓷釉卡片样式（一.2：暗包边 + 沉投影，禁亮色边框冒充层次）。
export function glazeCardStyle(t: SemanticTokens, dark: boolean): CSSProperties {
  return dark
    ? { background: t.card, border: "1px solid " + t.line, borderRadius: 8, boxShadow: "0 2px 8px rgba(0,0,0,0.35)" }
    : { background: t.card, border: "1px solid rgba(31,35,40,0.16)", borderRadius: 8, boxShadow: "0 2px 10px rgba(31,35,40,0.08)" };
}
