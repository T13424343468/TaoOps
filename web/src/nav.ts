// 菜单与页签共用导航表（FR-B12-1）：页签文案与菜单文案严格一致，不另起名。
export const NAV = [
  { key: "g-console", label: "中控", children: [
    { key: "/dash", label: "总览" },
    { key: "/nodes", label: "多机中控" },
    { key: "/term", label: "终端" },
    { key: "/monitor", label: "监控告警" },
  ]},
  { key: "g-site", label: "站点", children: [
    { key: "/site", label: "网站" },
    { key: "/webstats", label: "网站统计" },
    { key: "/ssl", label: "SSL 证书" },
    { key: "/lb", label: "负载均衡" },
    { key: "/mail", label: "邮局" },
  ]},
  { key: "g-data", label: "数据与文件", children: [
    { key: "/db", label: "数据库" },
    { key: "/db-replica", label: "主从复制" },
    { key: "/files", label: "文件" },
    { key: "/ftp", label: "FTP" },
    { key: "/backup", label: "备份还原" },
    { key: "/cron", label: "计划任务" },
  ]},
  { key: "g-deploy", label: "部署与编排", children: [
    { key: "/apps", label: "应用部署" },
    { key: "/docker", label: "Docker 管理" },
    { key: "/k8s", label: "K8s 集群" },
    { key: "/runtime", label: "运行时" },
    { key: "/env", label: "环境变量" },
    { key: "/migrate", label: "一键迁移" },
  ]},
  { key: "g-sec", label: "安全", children: [
    { key: "/waf", label: "WAF 防火墙" },
    { key: "/geo", label: "GEO 地区限制" },
    { key: "/fw", label: "主机防火墙" },
    { key: "/users", label: "用户管理" },
    { key: "/audit", label: "权限与审计" },
    { key: "/totp", label: "两步验证" },
  ]},
  { key: "g-ops", label: "运维", children: [
    { key: "/ai", label: "AI 运维" },
    { key: "/upgrade", label: "升级与规则包" },
    { key: "/push", label: "告警推送" },
    { key: "/logclean", label: "日志清理" },
    { key: "/settings", label: "系统设置" },
  ]},
];

// 路由路径 → 菜单文案。页签栏与侧栏菜单共用，保证文案一致。
export const LABELS: Record<string, string> = Object.fromEntries(
  NAV.flatMap((g) => g.children.map((c) => [c.key, c.label])),
);
