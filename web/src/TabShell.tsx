// FR-B12-1 页签式界面壳：宝塔式多页签，keep-alive 状态保持。
// 设计要点（PRD v0.6 评审通过）：
// - 页签内容用 display 切换保留组件实例（keep-alive），切换不卸载、不丢表单与滚动位置。
// - localStorage 版本键 taoops_tabs_v1 持久化，刷新恢复页签栏与激活页签。
// - 上限 15 个页签，第 16 个被拒并提示「先关闭再开」。
// - 首页（总览）固定不可关；右键菜单：关闭当前 / 关闭其他 / 关闭全部。
// - 激活页签与 hash 路由双向同步：菜单/直链开未开页签，点页签头切路由。
import { useEffect, useRef, useState } from "react";
import { Dropdown, message, theme } from "antd";
import { useLocation, useNavigate } from "react-router-dom";
import { PAGE_MAP, HOME_PATH } from "./pages/registry";
import { LABELS } from "./nav";

const TABS_KEY = "taoops_tabs_v1";
export const MAX_TABS = 15;

interface TabState {
  tabs: string[];
  active: string;
}

function loadSaved(): TabState | null {
  try {
    const raw = localStorage.getItem(TABS_KEY);
    if (!raw) return null;
    const p = JSON.parse(raw) as { v?: unknown; tabs?: unknown; active?: unknown };
    if (p?.v !== 1 || !Array.isArray(p.tabs)) return null;
    // 版本键防脏读：仅接受 v1 结构；过滤掉已不存在的路由。
    const tabs = (p.tabs as unknown[]).filter((t): t is string => typeof t === "string" && !!PAGE_MAP[t]);
    if (!tabs.includes(HOME_PATH)) tabs.unshift(HOME_PATH);
    const active = typeof p.active === "string" && tabs.includes(p.active) ? p.active : HOME_PATH;
    return { tabs, active };
  } catch {
    return null;
  }
}

export default function TabShell() {
  const nav = useNavigate();
  const loc = useLocation();
  const { token } = theme.useToken();
  const [msgApi, contextHolder] = message.useMessage();
  const [state, setState] = useState<TabState>(() => loadSaved() ?? { tabs: [HOME_PATH], active: HOME_PATH });
  const stateRef = useRef(state);
  stateRef.current = state;

  // 路由 → 页签：菜单点击或 hash 直链进入未开页面时自动新开；已开仅激活；超限拒绝并回退。
  useEffect(() => {
    const path = loc.pathname;
    const cur = stateRef.current;
    if (!PAGE_MAP[path]) return;
    if (cur.tabs.includes(path)) {
      if (cur.active !== path) setState({ ...cur, active: path });
      return;
    }
    if (cur.tabs.length >= MAX_TABS) {
      void msgApi.warning(`最多同时开 ${MAX_TABS} 个页签，请先关闭再开`);
      if (cur.active !== path) nav(cur.active, { replace: true });
      return;
    }
    setState({ tabs: [...cur.tabs, path], active: path });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loc.pathname]);

  // 页签 → 存储：任何页签变化即持久化（刷新恢复）。
  useEffect(() => {
    localStorage.setItem(TABS_KEY, JSON.stringify({ v: 1, tabs: state.tabs, active: state.active }));
  }, [state]);

  // 缺陷①修复（老板令 2026-12-03）：keep-alive 页签切回时广播激活事件，
  // 供页面重拉数据消除陈旧渲染（总览等）。首次挂载不广播（页面自身加载）。
  const activatedOnce = useRef(false);
  useEffect(() => {
    if (!activatedOnce.current) { activatedOnce.current = true; return; }
    window.dispatchEvent(new CustomEvent<string>("taoops_tab_activated", { detail: state.active }));
  }, [state.active]);

  const activate = (path: string) => {
    if (stateRef.current.active === path) return;
    setState((s) => ({ ...s, active: path }));
    nav(path);
  };

  const closeTab = (path: string) => {
    const cur = stateRef.current;
    if (path === HOME_PATH) return; // 首页固定不可关
    const idx = cur.tabs.indexOf(path);
    const tabs = cur.tabs.filter((t) => t !== path);
    let active = cur.active;
    if (active === path) {
      active = tabs[Math.min(idx, tabs.length - 1)] ?? HOME_PATH;
      nav(active, { replace: true });
    }
    setState({ tabs, active });
  };

  const closeOthers = (path: string) => {
    const tabs = stateRef.current.tabs.filter((t) => t === HOME_PATH || t === path);
    setState({ tabs, active: path });
    if (loc.pathname !== path) nav(path, { replace: true });
  };

  const closeAll = () => {
    setState({ tabs: [HOME_PATH], active: HOME_PATH });
    if (loc.pathname !== HOME_PATH) nav(HOME_PATH, { replace: true });
  };

  const tabStyle = (isActive: boolean): React.CSSProperties => ({
    cursor: "pointer",
    padding: "3px 10px",
    borderRadius: token.borderRadius,
    fontSize: 13,
    userSelect: "none",
    whiteSpace: "nowrap",
    border: `1px solid ${isActive ? token.colorPrimary : token.colorBorderSecondary}`,
    background: isActive ? token.colorPrimaryBg : token.colorBgContainer,
    color: isActive ? token.colorPrimary : token.colorText,
  });

  return (
    <div>
      {contextHolder}
      <div
        role="tablist"
        aria-label="页签栏"
        style={{ display: "flex", flexWrap: "wrap", gap: 6, marginBottom: 12, alignItems: "center" }}
      >
        {state.tabs.map((t) => {
          const label = LABELS[t] ?? t;
          const isActive = t === state.active;
          const menu = {
            items: [
              { key: "close", label: "关闭当前", disabled: t === HOME_PATH, onClick: () => closeTab(t) },
              { key: "closeOthers", label: "关闭其他", onClick: () => closeOthers(t) },
              { key: "closeAll", label: "关闭全部", onClick: closeAll },
            ],
          };
          return (
            <Dropdown key={t} trigger={["contextMenu"]} menu={menu}>
              <span role="tab" aria-selected={isActive} style={tabStyle(isActive)} onClick={() => activate(t)}>
                {label}
                {t !== HOME_PATH && (
                  <span
                    role="button"
                    aria-label={`关闭 ${label}`}
                    onClick={(e) => { e.stopPropagation(); closeTab(t); }}
                    style={{ marginLeft: 6, color: token.colorTextQuaternary }}
                  >
                    ×
                  </span>
                )}
              </span>
            </Dropdown>
          );
        })}
      </div>
      {/* keep-alive：已开页签的组件常驻，仅切换可见性；卸载时由各页自身 useEffect 清理（ECharts dispose 等）。 */}
      {state.tabs.map((t) => {
        const Comp = PAGE_MAP[t];
        return (
          <div key={t} style={{ display: t === state.active ? "block" : "none" }}>
            <Comp />
          </div>
        );
      })}
    </div>
  );
}
