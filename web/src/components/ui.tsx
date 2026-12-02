// 共享界面组件（总线制度 tao-design-standard v3.1：抽共享组件替换各页复制粘贴）。
// 覆盖：页面容器（统一页头+间距节奏）、表单栅格（四.1 对齐铁律）、空态（六.2 负阴抱阳）、
// 报错文案（七.1 三件套）、终端输出块（终端语义色豁免区）。
import type { ReactNode } from "react";
import { Card, Empty, Form, Space, Typography } from "antd";
import { SPACE, FONT, LIGHT_TOKENS, DARK_TOKENS, type SemanticTokens, glazeCardStyle } from "../styles/tokens";
import { useTheme } from "../theme";

/** 取当前语义令牌（随深浅主题切换，一.3）。 */
export function useTokens(): { t: SemanticTokens; dark: boolean } {
  const { theme } = useTheme();
  return { t: theme.dark_mode ? DARK_TOKENS : LIGHT_TOKENS, dark: theme.dark_mode };
}

/** 页面容器：统一页头（字号档位 FONT.page）+ 4/8 网格纵向节奏，替代各页散写 Space size。 */
export function PageStack({ title, extra, children }: { title?: string; extra?: ReactNode; children: ReactNode }) {
  return (
    <Space direction="vertical" size={SPACE.lg} style={{ width: "100%" }}>
      {(title || extra) && (
        <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: SPACE.md }}>
          {title && <Typography.Title level={4} style={{ margin: 0, fontSize: FONT.page }}>{title}</Typography.Title>}
          {extra}
        </div>
      )}
      {children}
    </Space>
  );
}

/** 瓷釉卡片：暗包边+沉投影（一.2），统一内边距节奏。 */
export function GlazeCard({ title, extra, children }: { title?: string; extra?: ReactNode; children: ReactNode }) {
  const { t, dark } = useTokens();
  return (
    <Card title={title} extra={extra} style={glazeCardStyle(t, dark)} styles={{ body: { padding: SPACE.lg } }}>
      {children}
    </Card>
  );
}

/** 表单栅格：vertical 布局 + 统一间距（四.1 对齐铁律：同一基线左右缘严格对齐，首元素不吃额外边距）。 */
export function StackForm({ children }: { children: ReactNode }) {
  return (
    <Form layout="vertical" style={{ rowGap: SPACE.md }} className="taoops-stack-form">
      {children}
    </Form>
  );
}

/** 空态（六.2 负阴抱阳）：空态必设计，不许白板。 */
export function GlazeEmpty({ text }: { text: string }) {
  return <Empty description={text} style={{ padding: SPACE.xl }} />;
}

/** 报错文案三件套（七.1）：发生了什么 + 为什么 + 能怎么办。 */
export function formatError(what: string, err: unknown): string {
  const why = err instanceof Error ? err.message : "网络或服务暂不可用";
  return `${what}失败：${why}，请稍后重试或检查节点连接`;
}

/** 终端输出块（终端语义色豁免区，二.3 登记）：黑底绿字是终端行业语义，不随主题。 */
export function TerminalBlock({ text, maxHeight = 300 }: { text: string; maxHeight?: number }) {
  return (
    <pre style={{
      background: "#000", color: "#0f0", padding: SPACE.sm, borderRadius: 4,
      maxHeight, overflow: "auto", fontSize: FONT.assist, whiteSpace: "pre-wrap", margin: 0,
    }}>{text}</pre>
  );
}
