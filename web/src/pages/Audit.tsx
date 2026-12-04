import { useCallback, useEffect, useState } from "react";
import { Button, Card, Table, Tabs, Tag, Typography, message } from "antd";
import { api } from "../api/client";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

interface AuditEntry {
  seq: number;
  ts: number;
  user: string;
  action: string;
  target?: string;
  detail?: string;
}

interface AuthUserRow {
  username: string;
  role: string;
}

interface LockoutRow {
  username: string;
  failures: number;
  unlockAtMs: number;
}

interface SecEvent {
  nodeId: string;
  ts: number;
  event: string;
  ip?: string;
}

export default function AuditPage() {
  const [entries, setEntries] = useState<AuditEntry[]>([]);
  const [users, setUsers] = useState<AuthUserRow[]>([]);
  const [lockouts, setLockouts] = useState<LockoutRow[]>([]);
  const [secEvents, setSecEvents] = useState<SecEvent[]>([]);
  const [chain, setChain] = useState<{ valid: boolean; broken_at_seq: number | null } | null>(null);
  const [msg, contextHolder] = message.useMessage();

  const loadAll = useCallback(() => {
    api<AuditEntry[]>("/api/audit").then(setEntries).catch(() => {});
    api<AuthUserRow[]>("/api/auth/users").then(setUsers).catch(() => {});
    api<LockoutRow[]>("/api/auth/lockouts").then(setLockouts).catch(() => {});
    api<SecEvent[]>("/api/sec/events").then(setSecEvents).catch(() => {});
    api<{ valid: boolean; broken_at_seq: number | null }>("/api/audit/verify").then(setChain).catch(() => {});
  }, []);

  useEffect(() => { loadAll(); }, [loadAll]);
  // 同型隐患修复（老板令 2026-12-04「必须修」）：切回页签重拉审计与安全事件。
  useRefreshOnTabActivate("/audit", loadAll);

  const auditTable = (
    <>
      <Button size="small" style={{ marginBottom: 8 }} onClick={() => window.open("/api/audit/export?format=csv")}>导出 CSV</Button>
      <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
        rowKey="seq" size="small" pagination={{ pageSize: 10 }} dataSource={entries} locale={{ emptyText: "暂无审计记录" }}
        columns={[
          { title: "#", dataIndex: "seq", width: 60 },
          { title: "时间", dataIndex: "ts", render: (t: number) => new Date(t).toLocaleString() },
          { title: "用户", dataIndex: "user" },
          { title: "操作", dataIndex: "action" },
          { title: "对象", dataIndex: "target" },
        ]}
      />
    </>
  );

  const usersTable = (
    <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
      rowKey="username" size="small" pagination={false} dataSource={users} locale={{ emptyText: "暂无锁定用户" }}
      columns={[
        { title: "用户名", dataIndex: "username" },
        { title: "角色", dataIndex: "role", render: (r: string) => <Tag color={r === "Admin" ? "red" : "blue"}>{r}</Tag> },
      ]}
    />
  );

  const lockoutTable = (
    <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
      rowKey="username" size="small" pagination={false} dataSource={lockouts} locale={{ emptyText: "暂无安全事件" }}
      columns={[
        { title: "用户名", dataIndex: "username" },
        { title: "失败次数", dataIndex: "failures" },
        { title: "锁定至", dataIndex: "unlockAtMs", render: (t: number) => (t > Date.now() ? new Date(t).toLocaleString() : "已解除") },
      ]}
    />
  );

  const secTable = (
    <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
      rowKey={(r: SecEvent) => `${r.nodeId}-${r.ts}-${r.event}`} size="small" pagination={{ pageSize: 10 }} dataSource={secEvents} locale={{ emptyText: "暂无审计记录" }}
      columns={[
        { title: "节点", dataIndex: "nodeId" },
        { title: "时间", dataIndex: "ts", render: (t: number) => new Date(t).toLocaleString() },
        { title: "类型", dataIndex: "event" },
        { title: "来源", dataIndex: "ip" },
      ]}
    />
  );


  return (
    <div>
      {contextHolder}
      <Typography.Title level={4}>权限与审计</Typography.Title>
      <Card size="small" style={{ marginBottom: 12 }}>
        审计链完整性：
        {chain === null ? "校验中…" : chain.valid
          ? <Tag color="green">哈希链完整</Tag>
          : <Tag color="red">链断裂于 #{chain.broken_at_seq}</Tag>}
        <Button size="small" style={{ marginLeft: 12 }} onClick={async () => {
          try { setChain(await api("/api/audit/verify")); msg.success("已复验"); } catch { msg.error("复验失败"); }
        }}>重新校验</Button>
      </Card>
      <Tabs
        items={[
          { key: "audit", label: "操作审计", children: auditTable },
          { key: "users", label: "用户与角色", children: usersTable },
          { key: "lockouts", label: "登录锁定", children: lockoutTable },
          { key: "sec", label: "防爆破事件", children: secTable },
        ]}
      />
    </div>
  );
}
