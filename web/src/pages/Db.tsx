import { useCallback, useEffect, useState } from "react";
import { Alert, Button, Card, Form, Input, Modal, Popconfirm, Select, Space, Table, Tag, Typography, message } from "antd";
import { api } from "../api/client";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

// 数据库页（真连 POST /api/nodes/{id}/db/ops，backlog B2 切真）。
// 库备份清单/建库/删库/备份/还原，走 db.manage 通道；backups 只读，create/drop/backup/restore 限 Operator+。
// FR-B1-3 phpMyAdmin 集成：部署/状态/单点跳转/卸载，走 /api/nodes/{id}/db/pma（查询只读，部署卸载限 Admin）。

interface NodeView {
  nodeId: string;
  hostname: string;
  commandConnected: boolean;
}

interface CmdOutcome {
  exit_code: number;
  output: string;
  request_id: string;
}

interface BackupRow {
  file: string;
}

async function dbOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/db/ops`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 120000, ...req }),
  });
}

// FR-B1-3 phpMyAdmin 接口。
interface PmaStatus {
  installed: boolean;
  healthy: boolean;
  version?: string;
  install_dir?: string;
  web_path?: string;
  port?: number;
  deployed_at?: string;
  reason?: string;
}

interface PmaEntry {
  url: string;
  web_path: string;
  port: number;
  token: string;
  expires_at: string;
}

async function pmaOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/db/pma`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 120000, ...req }),
  });
}

// backups 的结构化结果按模块约定落 Output JSON（字符串数组）。
function parseBackups(output: string): BackupRow[] {
  try {
    const parsed = JSON.parse(output);
    return Array.isArray(parsed) ? parsed.map((f) => ({ file: String(f) })) : [];
  } catch {
    return [];
  }
}

export default function Db() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [nodeId, setNodeId] = useState<string>("");
  const [engine, setEngine] = useState<string>("mysql");
  const [backups, setBackups] = useState<BackupRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [form] = Form.useForm();
  // FR-B1-3 phpMyAdmin 状态。
  const [pma, setPma] = useState<PmaStatus | null>(null);
  const [pmaDeploying, setPmaDeploying] = useState(false);
  const [pmaEntry, setPmaEntry] = useState<PmaEntry | null>(null);

  const loadNodes = useCallback(async () => {
    const list = await api<NodeView[]>("/api/nodes");
    setNodes(list);
    setNodeId((cur) => cur || list.find((n) => n.commandConnected)?.nodeId || list[0]?.nodeId || "");
  }, []);
  useEffect(() => { void loadNodes(); }, [loadNodes]);

  const refreshPma = useCallback(async () => {
    if (!nodeId) return;
    try {
      const res = await pmaOp(nodeId, { op: "pma_status" });
      setPma(res.exit_code === 0 ? (JSON.parse(res.output) as PmaStatus) : null);
    } catch {
      setPma(null);
    }
  }, [nodeId]);

  useEffect(() => { refreshPma(); }, [refreshPma]);

  const onPmaDeploy = async () => {
    const values = await form.validateFields(["pmaSource", "pmaVersion"]);
    setPmaDeploying(true);
    try {
      const res = await pmaOp(nodeId, { op: "pma_deploy", source: values.pmaSource, version: values.pmaVersion ?? "" });
      if (res.exit_code !== 0) {
        message.error(`phpMyAdmin 部署失败：${res.output}`);
        return;
      }
      message.success("phpMyAdmin 部署完成");
      refreshPma();
    } catch (e) {
      message.error(`phpMyAdmin 部署失败：${e instanceof Error ? e.message : "未知错误"}`);
    } finally {
      setPmaDeploying(false);
    }
  };

  const onPmaEntry = async () => {
    try {
      const res = await pmaOp(nodeId, { op: "pma_entry" });
      if (res.exit_code !== 0) {
        message.error(`获取入口失败：${res.output}`);
        return;
      }
      setPmaEntry(JSON.parse(res.output) as PmaEntry);
    } catch (e) {
      message.error(`获取入口失败：${e instanceof Error ? e.message : "未知错误"}`);
    }
  };

  const onPmaRemove = async () => {
    try {
      const res = await pmaOp(nodeId, { op: "pma_remove" });
      if (res.exit_code !== 0) {
        message.error(`phpMyAdmin 卸载失败：${res.output}`);
        return;
      }
      message.success("phpMyAdmin 已卸载");
      refreshPma();
    } catch (e) {
      message.error(`phpMyAdmin 卸载失败：${e instanceof Error ? e.message : "未知错误"}`);
    }
  };

  const refresh = useCallback(async () => {
    if (!nodeId) return;
    setLoading(true);
    try {
      const res = await dbOp(nodeId, { op: "backups", engine });
      setBackups(parseBackups(res.output));
    } catch {
      message.error("备份清单加载失败");
    } finally {
      setLoading(false);
    }
  }, [nodeId, engine]);

  useEffect(() => { refresh(); }, [refresh]);

  const refreshDb = useCallback(() => { void loadNodes(); void refreshPma(); void refresh(); }, [loadNodes, refreshPma, refresh]);
  useRefreshOnTabActivate("/db", refreshDb);

  const runOp = async (op: string, extra: Record<string, unknown>, okText: string) => {
    try {
      const res = await dbOp(nodeId, { op, engine, ...extra });
      if (res.exit_code !== 0) {
        message.error(`${okText}失败：${res.output}`);
        return;
      }
      message.success(okText + "完成");
      refresh();
    } catch (e) {
      message.error(`${okText}失败：${e instanceof Error ? e.message : "未知错误"}`);
    }
  };

  const onCreate = async () => {
    const values = await form.validateFields();
    await runOp("create", { name: values.name }, "建库");
  };

  const onBackup = async (name: string) => {
    await runOp("backup", { name }, "备份");
  };

  const onRestore = async (file: string) => {
    const values = form.getFieldValue("restoreName") as string | undefined;
    if (!values) { message.error("请先在下方填写还原目标库名"); return; }
    await runOp("restore", { name: values, dump: file }, "还原");
  };

  return (
    <Space direction="vertical" style={{ width: "100%" }} size="middle">
      <Card
        title={
          <Space>
            phpMyAdmin
            {pma?.installed && (pma.healthy
              ? <Tag color="green">运行中 v{pma.version}</Tag>
              : <Tag color="red">异常：{pma.reason}</Tag>)}
          </Space>
        }
      >
        {pma?.installed ? (
          <Space direction="vertical" style={{ width: "100%" }} size="small">
            <Typography.Text>
              安装目录 <code>{pma.install_dir}</code> · 访问路径 <code>{pma.web_path}</code> · 端口 {pma.port} · 部署于 {pma.deployed_at}
            </Typography.Text>
            <Space>
              <Button type="primary" onClick={onPmaEntry}>单点跳转</Button>
              <Popconfirm title="确认卸载 phpMyAdmin？安装目录将被删除。" onConfirm={onPmaRemove}>
                <Button danger>卸载</Button>
              </Popconfirm>
              <Button onClick={refreshPma}>刷新状态</Button>
            </Space>
            {!pma.healthy && <Alert type="warning" showIcon message={`完整性校验未通过：${pma.reason}`} />}
          </Space>
        ) : (
          <Form form={form} layout="inline" style={{ rowGap: 8 }}>
            <Form.Item name="pmaSource" label="发行目录" rules={[{ required: true, message: "请输入发行目录路径" }]}>
              <Input placeholder="如 /opt/releases/phpMyAdmin-5.2.1" style={{ minWidth: 280 }} />
            </Form.Item>
            <Form.Item name="pmaVersion" label="版本">
              <Input placeholder="留空自动识别" style={{ width: 140 }} />
            </Form.Item>
            <Button type="primary" loading={pmaDeploying} onClick={onPmaDeploy}>部署</Button>
          </Form>
        )}
      </Card>
      <Modal
        title="phpMyAdmin 单点跳转"
        open={pmaEntry !== null}
        onCancel={() => setPmaEntry(null)}
        footer={[
          <Button key="copy" type="primary" onClick={() => {
            if (pmaEntry) {
              navigator.clipboard.writeText(pmaEntry.token).then(() => message.success("Token 已复制"));
            }
          }}>复制 Token</Button>,
          <Button key="close" onClick={() => setPmaEntry(null)}>关闭</Button>,
        ]}
      >
        {pmaEntry && (
          <Space direction="vertical" style={{ width: "100%" }} size="small">
            <Typography.Text>入口地址：<a href={pmaEntry.url} target="_blank" rel="noreferrer">{pmaEntry.url}</a></Typography.Text>
            <Typography.Text>一次性 Token（5 分钟内有效，仅本次显示）：</Typography.Text>
            <Typography.Text copyable code style={{ wordBreak: "break-all" }}>{pmaEntry.token}</Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              Token 已注入节点侧 signon 会话，落盘仅存密文；过期后需重新获取。
            </Typography.Text>
          </Space>
        )}
      </Modal>
      <Card
        title="数据库"
        extra={
          <Space>
            <Select
              style={{ minWidth: 220 }}
              value={nodeId || undefined}
              onChange={setNodeId}
              options={nodes.map((n) => ({
                value: n.nodeId,
                label: `${n.hostname}${n.commandConnected ? "" : "（离线）"}`,
              }))}
              placeholder="选择节点"
            />
            <Select
              style={{ minWidth: 140 }}
              value={engine}
              onChange={setEngine}
              options={[
                { value: "mysql", label: "MySQL" },
                { value: "postgresql", label: "PostgreSQL" },
                { value: "redis", label: "Redis" },
                { value: "mongodb", label: "MongoDB" },
                { value: "sqlserver", label: "SQL Server" },
                { value: "sqlite", label: "SQLite" },
              ]}
            />
            <Button onClick={refresh}>刷新</Button>
          </Space>
        }
      >
        <Form form={form} layout="inline" style={{ marginBottom: 16, rowGap: 8 }}>
          <Form.Item name="name" label="库名" rules={[{ required: true, message: "请输入库名" }]}>
            <Input placeholder="如 app_prod" />
          </Form.Item>
          <Button type="primary" onClick={onCreate}>建库</Button>
          <Popconfirm title="确认对该库立即备份？">
            <Button onClick={async () => {
              const name = form.getFieldValue("name") as string | undefined;
              if (!name) { message.error("请先填写库名"); return; }
              await onBackup(name);
            }}>备份</Button>
          </Popconfirm>
          <Popconfirm title="确认删除该库？库内数据将全部丢失！" onConfirm={async () => {
            const name = form.getFieldValue("name") as string | undefined;
            if (!name) { message.error("请先填写库名"); return; }
            await runOp("drop", { name }, "删库");
          }}>
            <Button danger>删库</Button>
          </Popconfirm>
        </Form>
        <Table<BackupRow> sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey="file"
          loading={loading}
          dataSource={backups}
          pagination={false}
          locale={{ emptyText: "暂无备份文件" }}
          columns={[
            { title: "备份文件", dataIndex: "file", ellipsis: true },
            {
              title: "操作",
              width: 120,
              render: (_, row) => (
                <Popconfirm title={`确认用 ${row.file} 还原？目标库同名表将被覆盖。`} onConfirm={() => onRestore(row.file)}>
                  <Button size="small">还原</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          提示：还原前请在上方"库名"输入框填写目标库名；对已有库可点"备份"生成快照。
        </Typography.Text>
      </Card>
      {engine === "sqlite" && (
        <Card title="SQLite 完整性检查">
          <Popconfirm title="对填写的库文件执行 PRAGMA integrity_check？">
            <Button onClick={async () => {
              const name = form.getFieldValue("name") as string | undefined;
              if (!name) { message.error("请先填写库名"); return; }
              await runOp("sqlite_check", { name }, "完整性检查");
            }}>检查完整性</Button>
          </Popconfirm>
        </Card>
      )}
      {engine === "mysql" && (
        <Card title="增量备份（binlog）">
          <Space>
            <Button onClick={async () => {
              try {
                const res = await dbOp(nodeId, { op: "binlog_status" });
                message.info(res.output === "ON" ? "二进制日志已开启" : "二进制日志未开启，需先在 my.cnf 配置 log_bin 并重启");
              } catch { message.error("查询失败"); }
            }}>查询状态</Button>
            <Popconfirm title="刷新并备份全部二进制日志文件？">
              <Button onClick={async () => {
                try {
                  const res = await dbOp(nodeId, { op: "binlog_backup" });
                  if (res.exit_code !== 0) { message.error(`备份失败：${res.output}`); return; }
                  message.success("增量备份完成");
                } catch (e) { message.error(`备份失败：${e instanceof Error ? e.message : "未知错误"}`); }
              }}>立即备份</Button>
            </Popconfirm>
          </Space>
        </Card>
      )}
      {(engine === "mysql" || engine === "postgresql") && (
        <Card title="数据库配额">
          <Form.Item name="quotaLimits" label="限额（库名:字节，逗号分隔）">
            <Input placeholder="如 shop:1073741824,logs:536870912" style={{ minWidth: 320 }} />
          </Form.Item>
          <Space>
            <Button onClick={async () => {
              const limits = form.getFieldValue("quotaLimits") as string | undefined;
              if (!limits) { message.error("请先填写限额"); return; }
              try {
                const res = await dbOp(nodeId, { op: "quota_set", limits, action: "notify" });
                if (res.exit_code !== 0) { message.error(`保存失败：${res.output}`); return; }
                message.success("配额已保存（动作：通知）");
              } catch (e) { message.error(`保存失败：${e instanceof Error ? e.message : "未知错误"}`); }
            }}>保存限额</Button>
            <Button onClick={async () => {
              try {
                const res = await dbOp(nodeId, { op: "quota_check", quota_engine: engine });
                if (res.exit_code !== 0) { message.error(`查询失败：${res.output}`); return; }
                message.info(`用量：${res.output}`);
              } catch (e) { message.error(`查询失败：${e instanceof Error ? e.message : "未知错误"}`); }
            }}>查询用量</Button>
          </Space>
        </Card>
      )}
    </Space>
  );
}
