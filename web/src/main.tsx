import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { createHashRouter, RouterProvider } from "react-router-dom";
import { ConfigProvider, theme as antdTheme } from "antd";
import zhCN from "antd/locale/zh_CN";
import AppShell, { useAuthGate } from "./App";
import LoginPage from "./pages/Login";
import { DEFAULT_THEME, fetchServerTheme, isValidHexColor, loadLocalTheme, ThemeContext, type ThemeSettings } from "./theme";
import { DARK_TOKENS, LIGHT_TOKENS } from "./styles/tokens";
import AiPage from "./pages/Ai";
import NodesPage from "./pages/Nodes";
import DashPage from "./pages/Dash";
import WafPage from "./pages/Waf";
import AuditPage from "./pages/Audit";
import TermPage from "./pages/Term";
import BackupPage from "./pages/Backup";
import MigratePage from "./pages/Migrate";
import LbPage from "./pages/Lb";
import TotpPage from "./pages/Totp";
import PushPage from "./pages/Push";
import LogCleanPage from "./pages/LogClean";
import DbReplicaPage from "./pages/DbReplica";
import SslPage from "./pages/Ssl";
import FilesPage from "./pages/Files";
import MetricsPage from "./pages/Metrics";
import AppDeployPage from "./pages/AppDeploy";
import K8sPage from "./pages/K8s";
import DockerPage from "./pages/Docker";
import WebstatsPage from "./pages/Webstats";
import CronPage from "./pages/Cron";
import SitePage from "./pages/Site";
import DbPage from "./pages/Db";
import FtpPage from "./pages/Ftp";
import EnvPage from "./pages/Env";
import UpgradePage from "./pages/Upgrade";
import UsersPage from "./pages/Users";
import FwPage from "./pages/Fw";
import SettingsPage from "./pages/Settings";
import MailPage from "./pages/Mail";
import GeoPage from "./pages/Geo";
import RuntimePage from "./pages/Runtime";
// FR-A29/A30：ai、nodes 两页切真（B3 收口），ModulePage 占位全部退役。

const router = createHashRouter([
  { path: "/", element: <AppShell user={null!} onLogout={() => {}} />, children: [
    { path: "dash", element: <DashPage /> },
    { path: "nodes", element: <NodesPage /> },
    { path: "term", element: <TermPage /> },
    { path: "monitor", element: <MetricsPage /> },
    { path: "site", element: <SitePage /> },
    { path: "db", element: <DbPage /> },
    { path: "files", element: <FilesPage /> },
    { path: "ftp", element: <FtpPage /> },
    { path: "cron", element: <CronPage /> },
    { path: "env", element: <EnvPage /> },
    { path: "docker", element: <DockerPage /> },
    { path: "apps", element: <AppDeployPage /> },
    { path: "k8s", element: <K8sPage /> },
    { path: "webstats", element: <WebstatsPage /> },
    { path: "backup", element: <BackupPage /> },
    { path: "migrate", element: <MigratePage /> },
    { path: "lb", element: <LbPage /> },
    { path: "ssl", element: <SslPage /> },
    { path: "mail", element: <MailPage /> },
    { path: "waf", element: <WafPage /> },
    { path: "geo", element: <GeoPage /> },
    { path: "runtime", element: <RuntimePage /> },
    { path: "fw", element: <FwPage /> },
    { path: "users", element: <UsersPage /> },
    { path: "settings", element: <SettingsPage /> },
    { path: "audit", element: <AuditPage /> },
    { path: "totp", element: <TotpPage /> },
    { path: "ai", element: <AiPage /> },
    { path: "upgrade", element: <UpgradePage /> },
    { path: "push", element: <PushPage /> },
    { path: "logclean", element: <LogCleanPage /> },
    { path: "db-replica", element: <DbReplicaPage /> },
  ]},
]);

// Gate: login page until /api/auth/me succeeds; AppShell needs the real user.
// 主题（FR-B10-3）：先以 localStorage 缓存即时套用，登录后与后端 /api/themes 对齐。
function Root() {
  const { state, user, refresh } = useAuthGate();
  const [theme, setTheme] = useState<ThemeSettings>(() => loadLocalTheme());

  useEffect(() => {
    if (state !== "authed") return;
    fetchServerTheme().then(setTheme).catch(() => { /* 后端不可达时保留本地缓存 */ });
  }, [state]);

  if (state === "loading") return null;
  if (state === "anon" || !user) return <LoginPage onLogin={refresh} />;
  // 语义令牌 CSS 变量（二.1）：随深浅主题切换，供内联样式以 var() 引用，替代散写 hex。
  const tokens = theme.dark_mode ? DARK_TOKENS : LIGHT_TOKENS;
  const tokenVars = {
    "--taoops-paper": tokens.paper,
    "--taoops-card": tokens.card,
    "--taoops-ink": tokens.ink,
    "--taoops-warn": tokens.warn,
    "--taoops-warn-bg": tokens.warnBg,
    "--taoops-good": tokens.good,
    "--taoops-good-bg": tokens.goodBg,
    "--taoops-term-bg": "#000000",
    "--taoops-term-fg": "#00FF00",
  } as React.CSSProperties;
  return (
    <ConfigProvider locale={zhCN}
      theme={{
        token: { colorPrimary: isValidHexColor(theme.theme_color) ? theme.theme_color : DEFAULT_THEME.theme_color },
        algorithm: theme.dark_mode ? antdTheme.darkAlgorithm : antdTheme.defaultAlgorithm,
      }}>
      <div style={tokenVars}>
      <ThemeContext.Provider value={{ theme, setTheme }}>
        <RouterProvider router={createHashRouter([
          { path: "/", element: <AppShell user={user} onLogout={refresh} />, children: router.routes[0].children },
        ])} />
      </ThemeContext.Provider>
      </div>
    </ConfigProvider>
  );
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <Root />
  </StrictMode>,
);
