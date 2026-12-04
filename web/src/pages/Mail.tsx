import { useCallback, useEffect, useState } from "react";
import { Button, Card, Descriptions, Form, Input, Modal, Popconfirm, Select, Space, Table, Typography, message } from "antd";
import { api } from "../api/client";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

// 邮局页（FR-B11-1）：真连 POST /api/nodes/{id}/mail，走 mail.manage 通道。
// status/accounts_list 只读；setup/account_add/account_remove/dkim_gen/relay_test 限 Admin。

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

interface MailAccount {
  name: string;
  domain: string;
  created_at: string;
}

interface MailStatus {
  postfix_installed: boolean;
  dovecot_installed: boolean;
  postfix_running: boolean;
  dovecot_running: boolean;
  account_count: number;
  dkim_domains: number;
  hostname?: string;
}

interface DkimKey {
  domain: string;
  selector: string;
  dns_record: string;
  spf_record: string;
  dmarc_record: string;
}

async function mailOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/mail`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 120000, ...req }),
  });
}

function parseAccounts(output: string): MailAccount[] {
  try {
    const parsed = JSON.parse(output);
    return Array.isArray(parsed) ? parsed : [];
  } catch {
    return [];
  }
}

export default function Mail() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [nodeId, setNodeId] = useState<string>("");
  const [status, setStatus] = useState<MailStatus | null>(null);
  const [accounts, setAccounts] = useState<MailAccount[]>([]);
  const [loading, setLoading] = useState(false);
  const [addOpen, setAddOpen] = useState(false);
  const [setupOpen, setSetupOpen] = useState(false);
  const [dkimOpen, setDkimOpen] = useState(false);
  const [relayOpen, setRelayOpen] = useState(false);
  const [dkimKey, setDkimKey] = useState<DkimKey | null>(null);
  const [form] = Form.useForm();
  const [setupForm] = Form.useForm();
  const [dkimForm] = Form.useForm();
  const [relayForm] = Form.useForm();

  useEffect(() => {
    api<NodeView[]>("/api/nodes").then((list) => {
      setNodes(list);
      const first = list.find((n) => n.commandConnected) ?? list[0];
      if (first) setNodeId(first.nodeId);
    }).catch(() => message.error("节点列表加载失败"));
  }, []);

  const refresh = useCallback(async () => {
    if (!nodeId) return;
    setLoading(true);
    try {
      const [stRes, listRes] = await Promise.all([
        mailOp(nodeId, { op: "status" }),
        mailOp(nodeId, { op: "accounts_list" }),
      ]);
      setStatus(JSON.parse(stRes.output) as MailStatus);
      setAccounts(parseAccounts(listRes.output));
    } catch {
      message.error("邮局状态加载失败");
    } finally {
      setLoading(false);
    }
  }, [nodeId]);

  useEffect(() => { refresh(); }, [refresh]);
  // 同型隐患修复（老板令 2026-12-04「必须修」）：切回页签重拉邮局状态。
  useRefreshOnTabActivate("/mail", refresh);

  const runOp = async (req: Record<string, unknown>, okMsg: string) => {
    try {
      const res = await mailOp(nodeId, req);
      if (res.exit_code !== 0) {
        message.error(res.output || "操作失败");
        return null;
      }
      message.success(okMsg);
      return res;
    } catch (e) {
      message.error(`操作失败：${(e as Error).message}`);
      return null;
    }
  };

  const onAddAccount = async () => {
    const v = await form.validateFields();
    const res = await runOp({ op: "account_add", user: v.user, password: v.password, domain: v.domain }, "邮箱账号已创建");
    if (res) { setAddOpen(false); form.resetFields(); refresh(); }
  };

  const onRemove = async (name: string, domain: string) => {
    await runOp({ op: "account_remove", user: name, domain }, "邮箱账号已删除");
    refresh();
  };

  const onSetup = async () => {
    const v = await setupForm.validateFields();
    const res = await runOp({ op: "setup", domain: v.domain, hostname: v.hostname || undefined }, "邮局已配置并应用");
    if (res) { setSetupOpen(false); setupForm.resetFields(); refresh(); }
  };

  const onDkim = async () => {
    const v = await dkimForm.validateFields();
    const res = await runOp({ op: "dkim_gen", domain: v.domain, selector: v.selector || undefined }, "DKIM 密钥已生成");
    if (res) {
      setDkimKey(JSON.parse(res.output) as DkimKey);
      setDkimOpen(false);
      dkimForm.resetFields();
    }
  };

  const onRelay = async () => {
    const v = await relayForm.validateFields();
    const res = await runOp({ op: "relay_test", from: v.from, to: v.to, subject: v.subject || undefined }, "投递成功");
    if (res) { setRelayOpen(false); relayForm.resetFields(); }
  };

  return (
    <Space direction="vertical" size={16} style={{ width: "100%" }}>
      <Card
        title="自建邮局"
        extra={
          <Space>
            <Select value={nodeId} onChange={setNodeId} style={{ minWidth: 200 }}
              options={nodes.map((n) => ({ value: n.nodeId, label: `${n.hostname}${n.commandConnected ? "" : "（离线）"}` }))} />
            <Button onClick={refresh} loading={loading}>刷新</Button>
          </Space>
        }
      >
        {status && (
          <Descriptions size="small" column={3}>
            <Descriptions.Item label="Postfix">{status.postfix_installed ? (status.postfix_running ? "运行中" : "已装未运行") : "未安装"}</Descriptions.Item>
            <Descriptions.Item label="Dovecot">{status.dovecot_installed ? (status.dovecot_running ? "运行中" : "已装未运行") : "未安装"}</Descriptions.Item>
            <Descriptions.Item label="主机名">{status.hostname || "—"}</Descriptions.Item>
            <Descriptions.Item label="邮箱账号">{status.account_count}</Descriptions.Item>
            <Descriptions.Item label="DKIM 域名">{status.dkim_domains}</Descriptions.Item>
          </Descriptions>
        )}
        <Space style={{ marginTop: 16 }}>
          <Button type="primary" onClick={() => setSetupOpen(true)}>一键配置邮局</Button>
          <Button onClick={() => setDkimOpen(true)}>生成 DKIM 密钥</Button>
          <Button onClick={() => setRelayOpen(true)}>本机投递测试</Button>
          <Button type="primary" ghost onClick={() => setAddOpen(true)}>新增邮箱账号</Button>
        </Space>
      </Card>

      <Modal title="新增邮箱账号" open={addOpen} onCancel={() => setAddOpen(false)} onOk={onAddAccount} okText="创建">
        <Form form={form} layout="vertical">
          <Form.Item name="user" label="账号名" rules={[{ required: true, message: "请输入账号名" }]}>
            <Input placeholder="alice" />
          </Form.Item>
          <Form.Item name="domain" label="域名" rules={[{ required: true, message: "请输入域名" }]}>
            <Input placeholder="example.com" />
          </Form.Item>
          <Form.Item name="password" label="初始密码" rules={[{ required: true, message: "请输入初始密码" }]}>
            <Input.Password />
          </Form.Item>
        </Form>
      </Modal>

      <Card title="邮箱账号">
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey={(r) => `${r.name}@${r.domain}`}
          loading={loading}
          dataSource={accounts} locale={{ emptyText: "暂无邮箱账号" }}
          columns={[
            { title: "账号", render: (_: unknown, r: MailAccount) => `${r.name}@${r.domain}` },
            { title: "创建时间", dataIndex: "created_at" },
            {
              title: "操作",
              render: (_: unknown, r: MailAccount) => (
                <Popconfirm title={`删除 ${r.name}@${r.domain}？`} onConfirm={() => onRemove(r.name, r.domain)}>
                  <Button size="small" danger>删除</Button>
                </Popconfirm>
              ),
            },
          ]}
          pagination={false}
        />
      </Card>

      <Modal title="一键配置邮局" open={setupOpen} onCancel={() => setSetupOpen(false)} onOk={onSetup} okText="配置并应用">
        <Form form={setupForm} layout="vertical">
          <Form.Item name="domain" label="邮件域名" rules={[{ required: true, message: "请输入邮件域名" }]}>
            <Input placeholder="example.com" />
          </Form.Item>
          <Form.Item name="hostname" label="主机名（可选，默认 mail.域名）">
            <Input placeholder="mail.example.com" />
          </Form.Item>
        </Form>
        <Typography.Text type="secondary">配置写入前自动备份，postfix check / doveconf 校验通过才应用，失败自动回滚。外发生效需真实服务器与域名解析。</Typography.Text>
      </Modal>

      <Modal title="生成 DKIM 密钥" open={dkimOpen} onCancel={() => setDkimOpen(false)} onOk={onDkim} okText="生成">
        <Form form={dkimForm} layout="vertical">
          <Form.Item name="domain" label="域名" rules={[{ required: true, message: "请输入域名" }]}>
            <Input placeholder="example.com" />
          </Form.Item>
          <Form.Item name="selector" label="选择器（可选，默认 mail）">
            <Input placeholder="mail" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal title="本机投递测试" open={relayOpen} onCancel={() => setRelayOpen(false)} onOk={onRelay} okText="发送">
        <Form form={relayForm} layout="vertical">
          <Form.Item name="from" label="发件人" rules={[{ required: true, message: "请输入发件人" }]}>
            <Input placeholder="alice@example.com" />
          </Form.Item>
          <Form.Item name="to" label="收件人" rules={[{ required: true, message: "请输入收件人" }]}>
            <Input placeholder="bob@example.com" />
          </Form.Item>
          <Form.Item name="subject" label="主题（可选）">
            <Input placeholder="TaoOps relay test" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal title="DKIM / SPF / DMARC 记录" open={!!dkimKey} onCancel={() => setDkimKey(null)} footer={null} width={720}>
        {dkimKey && (
          <Space direction="vertical" style={{ width: "100%" }}>
            <Typography.Text strong>DKIM（{dkimKey.selector}._domainkey.{dkimKey.domain}）</Typography.Text>
            <Typography.Paragraph code copyable style={{ whiteSpace: "break-spaces" }}>{dkimKey.dns_record}</Typography.Paragraph>
            <Typography.Text strong>SPF</Typography.Text>
            <Typography.Paragraph code copyable>{dkimKey.spf_record}</Typography.Paragraph>
            <Typography.Text strong>DMARC</Typography.Text>
            <Typography.Paragraph code copyable>{dkimKey.dmarc_record}</Typography.Paragraph>
            <Typography.Text type="secondary">以上记录需在真实域名 DNS 生效后，对外发信才具备完整签名与反垃圾能力。</Typography.Text>
          </Space>
        )}
      </Modal>
    </Space>
  );
}
