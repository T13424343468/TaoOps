import type { ComponentType } from "react";
import AiPage from "./Ai";
import NodesPage from "./Nodes";
import DashPage from "./Dash";
import WafPage from "./Waf";
import AuditPage from "./Audit";
import TermPage from "./Term";
import BackupPage from "./Backup";
import MigratePage from "./Migrate";
import LbPage from "./Lb";
import TotpPage from "./Totp";
import PushPage from "./Push";
import LogCleanPage from "./LogClean";
import DbReplicaPage from "./DbReplica";
import SslPage from "./Ssl";
import FilesPage from "./Files";
import MetricsPage from "./Metrics";
import AppDeployPage from "./AppDeploy";
import K8sPage from "./K8s";
import DockerPage from "./Docker";
import WebstatsPage from "./Webstats";
import CronPage from "./Cron";
import SitePage from "./Site";
import DbPage from "./Db";
import FtpPage from "./Ftp";
import EnvPage from "./Env";
import UpgradePage from "./Upgrade";
import UsersPage from "./Users";
import FwPage from "./Fw";
import SettingsPage from "./Settings";
import MailPage from "./Mail";
import GeoPage from "./Geo";
import RuntimePage from "./Runtime";

// 页面注册表：路由路径 → 组件。页签壳（keep-alive）与路由共用，避免双份维护。
export const PAGE_MAP: Record<string, ComponentType> = {
  "/dash": DashPage,
  "/nodes": NodesPage,
  "/term": TermPage,
  "/monitor": MetricsPage,
  "/site": SitePage,
  "/db": DbPage,
  "/files": FilesPage,
  "/ftp": FtpPage,
  "/cron": CronPage,
  "/env": EnvPage,
  "/docker": DockerPage,
  "/apps": AppDeployPage,
  "/k8s": K8sPage,
  "/webstats": WebstatsPage,
  "/backup": BackupPage,
  "/migrate": MigratePage,
  "/lb": LbPage,
  "/ssl": SslPage,
  "/mail": MailPage,
  "/waf": WafPage,
  "/geo": GeoPage,
  "/runtime": RuntimePage,
  "/fw": FwPage,
  "/users": UsersPage,
  "/settings": SettingsPage,
  "/audit": AuditPage,
  "/totp": TotpPage,
  "/ai": AiPage,
  "/upgrade": UpgradePage,
  "/push": PushPage,
  "/logclean": LogCleanPage,
  "/db-replica": DbReplicaPage,
};

export const HOME_PATH = "/dash";
