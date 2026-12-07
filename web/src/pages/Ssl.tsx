import { useCallback, useEffect, useState } from "react";
import { Alert, Button, Card, Form, Input, InputNumber, Popconfirm, Select, Space, Table, Tag, Typography, message } from "antd";
import { api } from "../api/client";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

// FR-A21 SSL 证书管理（真连 POST /api/nodes/{id}/ssl，契约 §14）。
// Let's Encrypt 签发/续期（80 端口预检）、证书上传、自签兜底、清单与到期展示；
// 到期前 30 天自动续期与失败告警由面板每 24h 巡检。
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

interface CertEntry {
  domain: string;
  cert_path: string;
  key_path?: string;
  issuer: string;
  not_after: string;
}

async function sslOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/ssl`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 30000, ...req }),
  });
}

const issuerTag: Record<string, React.ReactNode> = {
  letsencrypt: <Tag color="green">Let's Encrypt</Tag>,
  uploaded: <Tag color="blue">上传</Tag>,
  selfsigned: <Tag color="orange">自签</Tag>,
};

// FR-B6-1/B6-2 ACME DNS-01 签发（契约 /api/acme/orders、/api/acme/dns-providers、/api/certs/{id}/autodeploy）。
interface DnsProviderView {
  id: number;
  name: string;
  providerType: string;
  createdAt: string;
  akMask: string;
}

interface AcmeOrderView {
  id: number;
  domain: string;
  status: string;
  createdAt: string;
  autodeployEnabled?: boolean;
  deployTargetDir?: string;
  lastDeployResult?: string;
}

const statusTag: Record<string, React.ReactNode> = {
  pending: <Tag color="gold">等待挑战</Tag>,
  ready: <Tag color="cyan">就绪</Tag>,
  processing: <Tag color="blue">处理中</Tag>,
  valid: <Tag color="green">已签发</Tag>,
  invalid: <Tag color="red">失败</Tag>,
};

export default function SslPage() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [nodeId, setNodeId] = useState<string>("");
  const [certs, setCerts] = useState<CertEntry[]>([]);
  const [busy, setBusy] = useState(false);
  const [precheckOut, setPrecheckOut] = useState<string>("");
  const [msg, contextHolder] = message.useMessage();

  const loadNodes = useCallback(async () => {
    const list = await api<NodeView[]>("/api/nodes");
    setNodes(list);
    setNodeId((cur) => cur || list[0]?.nodeId || "");
  }, []);

  const loadCerts = useCallback(async (id: string) => {
    if (!id) return;
    try {
      const r = await sslOp(id, { op: "list" });
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      try { setCerts(JSON.parse(r.output) as CertEntry[]); }
      catch { setCerts([]); }
    } catch (e) {
      msg.error(`加载证书清单失败：${(e as Error).message}`);
    }
  }, [msg]);

  useEffect(() => { void loadNodes(); }, [loadNodes]);
  useEffect(() => { void loadCerts(nodeId); }, [nodeId, loadCerts]);

  const run = async (req: Record<string, unknown>, ok: string) => {
    if (!nodeId) { msg.warning("先选择节点"); return; }
    setBusy(true);
    try {
      const r = await sslOp(nodeId, req);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      msg.success(ok);
      await loadCerts(nodeId);
      return r;
    } catch (e) {
      msg.error(`操作失败：${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  const precheck = async (values: { domain: string }) => {
    const r = await run({ op: "precheck", domain: values.domain }, "80 端口可达");
    if (r) setPrecheckOut(r.output);
  };

  const issue = async (values: { domain: string; email: string; webroot: string }) => {
    await run({ op: "issue", domain: values.domain, email: values.email, webroot: values.webroot }, "签发完成");
  };

  const upload = async (values: { domain: string; certPem: string; keyPem: string }) => {
    await run({ op: "upload", domain: values.domain, cert_pem: values.certPem, key_pem: values.keyPem }, "证书已上传");
  };

  const selfsign = async (values: { domain: string; days?: number }) => {
    await run({ op: "selfsign", domain: values.domain, days: values.days }, "自签证书已生成");
  };

  const renew = async (domain: string) => {
    await run({ op: "renew", domain }, `已续期 ${domain}`);
  };

  // ---- ACME：DNS 凭据与订单（B6-1/B6-2）----
  const [providers, setProviders] = useState<DnsProviderView[]>([]);
  const [orders, setOrders] = useState<AcmeOrderView[]>([]);

  const loadAcme = useCallback(async () => {
    try {
      setProviders(await api<DnsProviderView[]>("/api/acme/dns-providers"));
      setOrders(await api<AcmeOrderView[]>("/api/acme/orders"));
    } catch (e) {
      msg.error(`加载 ACME 数据失败：${(e as Error).message}`);
    }
  }, [msg]);

  useEffect(() => { void loadAcme(); }, [loadAcme]);

  const refreshSsl = useCallback(() => { void loadNodes(); void loadCerts(nodeId); void loadAcme(); }, [loadNodes, loadCerts, loadAcme, nodeId]);
  useRefreshOnTabActivate("/ssl", refreshSsl);

  const addProvider = async (values: { name: string; providerType: string; accessKey: string; secretKey?: string }) => {
    try {
      await api("/api/acme/dns-providers", { method: "POST", body: JSON.stringify(values) });
      msg.success("DNS 凭据已保存（密文落盘）");
      await loadAcme();
    } catch (e) {
      msg.error(`保存失败：${(e as Error).message}`);
    }
  };

  const removeProvider = async (id: number) => {
    try {
      await api(`/api/acme/dns-providers/${id}`, { method: "DELETE" });
      msg.success("已删除");
      await loadAcme();
    } catch (e) {
      msg.error(`删除失败：${(e as Error).message}`);
    }
  };

  const createOrder = async (values: { domain: string; providerId: number; email: string }) => {
    try {
      await api("/api/acme/orders", { method: "POST", body: JSON.stringify(values) });
      msg.success("签发完成");
      await loadAcme();
    } catch (e) {
      msg.error(`签发失败：${(e as Error).message}`);
    }
  };

  const pollOrder = async (id: number) => {
    try {
      await api(`/api/acme/orders/${id}/poll`, { method: "POST" });
      msg.success("状态已刷新");
      await loadAcme();
    } catch (e) {
      msg.error(`刷新失败：${(e as Error).message}`);
    }
  };

  const setAutodeploy = async (id: number, enabled: boolean, targetDir: string) => {
    try {
      await api(`/api/certs/${id}/autodeploy`, { method: "PUT", body: JSON.stringify({ enabled, targetDir }) });
      msg.success(enabled ? `自动部署已开启（${targetDir}）` : "自动部署已关闭");
      await loadAcme();
    } catch (e) {
      msg.error(`设置失败：${(e as Error).message}`);
    }
  };

  return (
    <div>
      {contextHolder}
      <Typography.Title level={4}>SSL 证书</Typography.Title>
      <Alert type="info" showIcon style={{ marginBottom: 12 }}
        message="Let's Encrypt 证书签发与自动续期（HTTP-01，要求 80 端口公网可达）；到期前 30 天面板每日自动尝试续期，失败产生告警；离线场景可用自签证书兜底。" />
      <Space style={{ marginBottom: 12 }}>
        <Select
          style={{ width: 260 }}
          value={nodeId || undefined}
          placeholder="节点"
          onChange={setNodeId}
          options={nodes.map((n) => ({ value: n.nodeId, label: `${n.hostname} (${n.nodeId.slice(0, 8)})` }))}
        />
        <Button loading={busy} onClick={() => void loadCerts(nodeId)}>刷新清单</Button>
      </Space>

      <Card size="small" title="证书清单">
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          size="small"
          rowKey="domain"
          dataSource={certs} locale={{ emptyText: "暂无证书" }}
          pagination={false}
          columns={[
            { title: "域名", dataIndex: "domain" },
            { title: "签发方", dataIndex: "issuer", render: (v: string) => issuerTag[v] ?? v },
            { title: "到期时间", dataIndex: "not_after" },
            { title: "证书路径", dataIndex: "cert_path", ellipsis: true },
            {
              title: "操作",
              render: (_: unknown, rec: CertEntry) => (
                <Popconfirm title={`对 ${rec.domain} 执行续期，确认？`} onConfirm={() => void renew(rec.domain)}>
                  <Button size="small" loading={busy}>续期</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
      </Card>

      <Card size="small" title="80 端口预检" style={{ marginTop: 12 }}>
        <Form layout="inline" onFinish={precheck}>
          <Form.Item name="domain" rules={[{ required: true, message: "域名必填" }]}>
            <Input placeholder="域名（如 example.com）" style={{ width: 240 }} />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>预检</Button>
          </Form.Item>
        </Form>
        {precheckOut && <Typography.Text type="secondary" style={{ marginTop: 8, display: "block" }}>{precheckOut}</Typography.Text>}
      </Card>

      <Card size="small" title="签发 Let's Encrypt 证书" style={{ marginTop: 12 }}>
        <Form layout="inline" onFinish={issue}>
          <Form.Item name="domain" rules={[{ required: true, message: "域名必填" }]}>
            <Input placeholder="域名" style={{ width: 180 }} />
          </Form.Item>
          <Form.Item name="email" rules={[{ required: true, message: "邮箱必填" }]}>
            <Input placeholder="邮箱" style={{ width: 200 }} />
          </Form.Item>
          <Form.Item name="webroot" rules={[{ required: true, message: "站点根目录必填" }]}>
            <Input placeholder="站点根目录（如 /var/www）" style={{ width: 220 }} />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>签发</Button>
          </Form.Item>
        </Form>
      </Card>

      <Card size="small" title="上传已有证书" style={{ marginTop: 12 }}>
        <Form layout="vertical" onFinish={upload}>
          <Form.Item name="domain" rules={[{ required: true, message: "域名必填" }]}>
            <Input placeholder="域名" style={{ width: 240 }} />
          </Form.Item>
          <Form.Item name="certPem" rules={[{ required: true, message: "证书 PEM 必填" }]}>
            <Input.TextArea rows={3} placeholder="证书 PEM（fullchain）" />
          </Form.Item>
          <Form.Item name="keyPem" rules={[{ required: true, message: "私钥 PEM 必填" }]}>
            <Input.TextArea rows={3} placeholder="私钥 PEM（落盘权限 600）" />
          </Form.Item>
          <Button type="primary" htmlType="submit" loading={busy}>上传</Button>
        </Form>
      </Card>

      <Card size="small" title="自签证书（离线兜底）" style={{ marginTop: 12 }}>
        <Form layout="inline" onFinish={selfsign} initialValues={{ days: 3650 }}>
          <Form.Item name="domain" rules={[{ required: true, message: "域名必填" }]}>
            <Input placeholder="域名" style={{ width: 200 }} />
          </Form.Item>
          <Form.Item name="days">
            <InputNumber min={1} placeholder="有效天数" style={{ width: 120 }} />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit" loading={busy}>生成</Button>
          </Form.Item>
        </Form>
      </Card>

      <Card size="small" title="ACME DNS 凭据（DNS-01）" style={{ marginTop: 12 }}>
        <Alert type="info" showIcon style={{ marginBottom: 12 }}
          message="DNS-01 签发无需 80 端口公网可达；凭据 AES 加密落盘，接口只回脱敏指纹。" />
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          size="small"
          rowKey="id"
          dataSource={providers} locale={{ emptyText: "暂无证书服务商" }}
          pagination={false}
          style={{ marginBottom: 12 }}
          columns={[
            { title: "名称", dataIndex: "name" },
            { title: "提供商", dataIndex: "providerType" },
            { title: "AccessKey 指纹", dataIndex: "akMask" },
            {
              title: "操作",
              render: (_: unknown, rec: DnsProviderView) => (
                <Popconfirm title={`删除凭据 ${rec.name}，确认？`} onConfirm={() => void removeProvider(rec.id)}>
                  <Button size="small" danger>删除</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
        <Form layout="inline" onFinish={addProvider}>
          <Form.Item name="name" rules={[{ required: true, message: "名称必填" }]}>
            <Input placeholder="凭据名称" style={{ width: 140 }} />
          </Form.Item>
          <Form.Item name="providerType" rules={[{ required: true, message: "提供商必选" }]}>
            <Select style={{ width: 130 }} placeholder="提供商"
              options={[
                { value: "cloudflare", label: "Cloudflare" },
                { value: "aliyun", label: "阿里云 DNS" },
                { value: "tencent", label: "腾讯云 DNSPod" },
              ]} />
          </Form.Item>
          <Form.Item name="accessKey" rules={[{ required: true, message: "AccessKey 必填" }]}>
            <Input placeholder="AccessKey / API Token" style={{ width: 200 }} />
          </Form.Item>
          <Form.Item name="secretKey">
            <Input.Password placeholder="SecretKey（阿里云/腾讯云）" style={{ width: 200 }} />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit">保存凭据</Button>
          </Form.Item>
        </Form>
      </Card>

      <Card size="small" title="ACME 签发订单（DNS-01）" style={{ marginTop: 12 }}>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          size="small"
          rowKey="id"
          dataSource={orders} locale={{ emptyText: "暂无签发订单" }}
          pagination={false}
          style={{ marginBottom: 12 }}
          columns={[
            { title: "ID", dataIndex: "id", width: 60 },
            { title: "域名", dataIndex: "domain" },
            { title: "状态", dataIndex: "status", render: (v: string) => statusTag[v] ?? v },
            { title: "自动部署", render: (_: unknown, rec: AcmeOrderView) =>
              rec.autodeployEnabled ? <Tag color="green">{rec.deployTargetDir}</Tag> : <Tag>关闭</Tag> },
            { title: "最近部署", dataIndex: "lastDeployResult", ellipsis: true },
            {
              title: "操作",
              render: (_: unknown, rec: AcmeOrderView) => (
                <Space>
                  <Button size="small" onClick={() => void pollOrder(rec.id)}>刷新状态</Button>
                  {rec.status === "valid" && (
                    <Popconfirm
                      title={<Form layout="vertical" id={`ad-${rec.id}`}
                        onFinish={(v: { targetDir: string }) => setAutodeploy(rec.id, true, v.targetDir)}>
                        <Form.Item name="targetDir" rules={[
                          { required: true, message: "目标目录必填（绝对路径）" },
                          { validator: (_, v: string) => (v && !v.startsWith("/") ? Promise.reject("必须为绝对路径") : Promise.resolve()) },
                        ]}>
                          <Input placeholder="目标目录（如 /var/www/certs）" />
                        </Form.Item>
                      </Form>}
                      icon={null}
                      onConfirm={() => {
                        const form = document.getElementById(`ad-${rec.id}`) as HTMLFormElement | null;
                        form?.requestSubmit();
                      }}
                    >
                      <Button size="small">开启自动部署</Button>
                    </Popconfirm>
                  )}
                  {rec.autodeployEnabled && (
                    <Button size="small" onClick={() => void setAutodeploy(rec.id, false, rec.deployTargetDir ?? "")}>关闭自动部署</Button>
                  )}
                </Space>
              ),
            },
          ]}
        />
        <Form layout="inline" onFinish={createOrder}>
          <Form.Item name="domain" rules={[{ required: true, message: "域名必填" }]}>
            <Input placeholder="域名" style={{ width: 180 }} />
          </Form.Item>
          <Form.Item name="providerId" rules={[{ required: true, message: "DNS 凭据必选" }]}>
            <Select style={{ width: 180 }} placeholder="DNS 凭据"
              options={providers.map((p) => ({ value: p.id, label: `${p.name} (${p.providerType})` }))} />
          </Form.Item>
          <Form.Item name="email" rules={[{ required: true, message: "邮箱必填" }]}>
            <Input placeholder="账号邮箱" style={{ width: 200 }} />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit">签发</Button>
          </Form.Item>
        </Form>
      </Card>
    </div>
  );
}
