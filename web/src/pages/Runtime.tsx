import { useCallback, useEffect, useState } from "react";
import { Button, Card, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Switch, Table, Tabs, Tag, Typography, message } from "antd";
import { api } from "../api/client";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

// 运行时页（FR-B1-4 项目生命周期 + FR-B1-7/B9-3 进程守护）：真连 POST /api/nodes/{id}/runtime。
// project_* 操作走 runtime.projects 通道，其余走 runtime.guard（后端 RuntimePolicy 分级：
// 查询只读、变更限 Operator、未知默认拒绝）。守护与拉起共用同一引擎，不重复实现。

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

interface RuntimeProject {
  id: string;
  name: string;
  kind: string; // node|python|go|dotnet|java
  start_cmd: string;
  work_dir: string;
  port: number;
  autostart: boolean;
  created_at: string;
}

interface ProjectStatus {
  id: string;
  running: boolean;
  pids: number[];
  port_open?: boolean;
  detail?: string;
}

interface GuardRule {
  id: string;
  name: string;
  match: string;
  match_mode: string; // name | cmdline
  restart_cmd: string;
  cooldown_sec: number;
  enabled: boolean;
  work_dir?: string;
}

interface GuardStatus {
  id: string;
  alive: boolean;
  pids: number[];
  restarted: boolean;
  error?: string;
}

async function runtimeOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/runtime`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 60000, ...req }),
  });
}

function parseJson<T>(output: string, key: string): T[] {
  try {
    const parsed = JSON.parse(output);
    const arr = parsed?.[key] ?? parsed;
    return Array.isArray(arr) ? arr : [];
  } catch {
    return [];
  }
}

const kindLabel: Record<string, string> = {
  node: "Node.js",
  python: "Python",
  go: "Go",
  dotnet: ".NET",
  java: "Java",
};

const kindOptions = Object.entries(kindLabel).map(([value, label]) => ({ value, label }));

export default function Runtime() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [nodeId, setNodeId] = useState<string>("");
  const [projects, setProjects] = useState<RuntimeProject[]>([]);
  const [statuses, setStatuses] = useState<Record<string, ProjectStatus>>({});
  const [rules, setRules] = useState<GuardRule[]>([]);
  const [guardStatus, setGuardStatus] = useState<GuardStatus[]>([]);
  const [loading, setLoading] = useState(false);
  const [projModalOpen, setProjModalOpen] = useState(false);
  const [ruleModalOpen, setRuleModalOpen] = useState(false);
  const [projForm] = Form.useForm();
  const [ruleForm] = Form.useForm();
  const [msg, contextHolder] = message.useMessage();

  useEffect(() => {
    api<NodeView[]>("/api/nodes").then((list) => {
      setNodes(list);
      const first = list.find((n) => n.commandConnected) ?? list[0];
      if (first) setNodeId(first.nodeId);
    }).catch(() => msg.error("节点列表加载失败"));
  }, [msg]);

  const refresh = useCallback(async () => {
    if (!nodeId) return;
    setLoading(true);
    try {
      const [pl, gl] = await Promise.all([
        runtimeOp(nodeId, { op: "project_list" }),
        runtimeOp(nodeId, { op: "list" }),
      ]);
      setProjects(parseJson<RuntimeProject>(pl.output, "projects"));
      setRules(parseJson<GuardRule>(gl.output, "rules"));
    } catch (e) {
      msg.error(`加载失败：${(e as Error).message}`);
    } finally {
      setLoading(false);
    }
  }, [nodeId, msg]);

  useEffect(() => { void refresh(); }, [refresh]);
  // 同型隐患修复（老板令 2026-12-04「必须修」）：切回页签重拉运行时与守护规则。
  useRefreshOnTabActivate("/runtime", refresh);

  const run = async (req: Record<string, unknown>, okText: string) => {
    try {
      const res = await runtimeOp(nodeId, req);
      if (res.exit_code !== 0) {
        msg.error(`${okText}失败：${res.output || `退出码 ${res.exit_code}`}`);
        return res;
      }
      msg.success(okText);
      await refresh();
      return res;
    } catch (e) {
      msg.error(`${okText}失败：${(e as Error).message}`);
      return null;
    }
  };

  const showStatus = async (id: string) => {
    try {
      const res = await runtimeOp(nodeId, { op: "project_status", id });
      if (res.exit_code !== 0) { msg.error(`状态获取失败：${res.output}`); return; }
      const st = JSON.parse(res.output) as ProjectStatus;
      setStatuses((s) => ({ ...s, [id]: st }));
      msg.info(st.running ? `运行中（PID ${st.pids.join(", ")}${st.port_open ? "，端口在线" : ""}）` : `未运行${st.detail ? `：${st.detail}` : ""}`);
    } catch (e) {
      msg.error(`状态获取失败：${(e as Error).message}`);
    }
  };

  const checkGuard = async () => {
    try {
      const res = await runtimeOp(nodeId, { op: "check" });
      if (res.exit_code !== 0) { msg.error(`巡检失败：${res.output}`); return; }
      const parsed = JSON.parse(res.output);
      const arr: GuardStatus[] = Array.isArray(parsed?.status) ? parsed.status : [];
      setGuardStatus(arr);
      const restarted = arr.filter((s) => s.restarted).length;
      const dead = arr.filter((s) => !s.alive).length;
      msg.info(`巡检完成：${arr.length} 条规则，存活 ${arr.length - dead}，本轮拉起 ${restarted}`);
    } catch (e) {
      msg.error(`巡检失败：${(e as Error).message}`);
    }
  };

  const statusTag = (p: RuntimeProject) => {
    const st = statuses[p.id];
    if (!st) return <Tag>未知</Tag>;
    return st.running ? <Tag color="green">运行中</Tag> : <Tag color="red">已停止</Tag>;
  };

  const guardStatusOf = (rule: GuardRule): GuardStatus | undefined =>
    guardStatus.find((s) => s.id === rule.id);

  const projectColumns = [
    { title: "名称", render: (_: unknown, p: RuntimeProject) => `${p.name} (${p.id})` },
    { title: "类型", width: 90, render: (_: unknown, p: RuntimeProject) => kindLabel[p.kind] ?? p.kind },
    { title: "启动命令", dataIndex: "start_cmd", ellipsis: true },
    { title: "目录", dataIndex: "work_dir", ellipsis: true },
    { title: "端口", width: 70, render: (_: unknown, p: RuntimeProject) => (p.port > 0 ? p.port : "-") },
    { title: "自启", width: 70, render: (_: unknown, p: RuntimeProject) => (p.autostart ? <Tag color="blue">开</Tag> : <Tag>关</Tag>) },
    { title: "状态", width: 90, render: (_: unknown, p: RuntimeProject) => statusTag(p) },
    {
      title: "操作", width: 250,
      render: (_: unknown, p: RuntimeProject) => (
        <Space size="small" wrap>
          <Button size="small" onClick={() => void run({ op: "project_start", id: p.id }, "已启动")}>启动</Button>
          <Button size="small" onClick={() => void run({ op: "project_stop", id: p.id }, "已停止")}>停止</Button>
          <Button size="small" onClick={() => void showStatus(p.id)}>状态</Button>
          <Popconfirm title="删除项目会先停止进程，确定？" onConfirm={() => void run({ op: "project_delete", id: p.id }, "已删除")}>
            <Button size="small" danger>删除</Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  const ruleColumns = [
    { title: "名称", render: (_: unknown, r: GuardRule) => `${r.name} (${r.id})` },
    { title: "匹配", dataIndex: "match", ellipsis: true },
    { title: "方式", width: 90, render: (_: unknown, r: GuardRule) => (r.match_mode === "cmdline" ? "命令行" : "进程名") },
    { title: "重启命令", dataIndex: "restart_cmd", ellipsis: true },
    { title: "冷却", width: 80, render: (_: unknown, r: GuardRule) => `${r.cooldown_sec}s` },
    {
      title: "启用", width: 80,
      render: (_: unknown, r: GuardRule) => (
        <Switch checked={r.enabled} onChange={(v) => void run({ op: "set", id: r.id, name: r.name, match: r.match, match_mode: r.match_mode, restart_cmd: r.restart_cmd, cooldown_sec: r.cooldown_sec, enabled: v }, v ? "已启用" : "已停用")} />
      ),
    },
    {
      title: "巡检", width: 110,
      render: (_: unknown, r: GuardRule) => {
        const st = guardStatusOf(r);
        if (!st) return <Tag>未巡检</Tag>;
        return st.alive ? <Tag color="green">存活</Tag> : <Tag color="red">掉线</Tag>;
      },
    },
    {
      title: "操作", width: 90,
      render: (_: unknown, r: GuardRule) => (
        <Popconfirm title="删除守护规则？被守护进程不会被停止。" onConfirm={() => void run({ op: "delete", id: r.id }, "已删除")}>
          <Button size="small" danger>删除</Button>
        </Popconfirm>
      ),
    },
  ];

  const submitProject = async () => {
    const v = await projForm.validateFields();
    const res = await run({
      op: "project_create", id: v.id, name: v.name, kind: v.kind,
      start_cmd: v.start_cmd, work_dir: v.work_dir,
      port: v.port ?? 0, autostart: v.autostart ?? false,
    }, "项目已创建");
    if (res) { setProjModalOpen(false); projForm.resetFields(); }
  };

  const submitRule = async () => {
    const v = await ruleForm.validateFields();
    const res = await run({
      op: "set", id: v.id, name: v.name, match: v.match, match_mode: v.match_mode,
      restart_cmd: v.restart_cmd, cooldown_sec: v.cooldown_sec ?? 60, enabled: true,
    }, "规则已保存");
    if (res) { setRuleModalOpen(false); ruleForm.resetFields(); }
  };

  return (
    <Card
      title="运行时"
      extra={
        <Space>
          <Select style={{ minWidth: 180 }} value={nodeId || undefined} onChange={setNodeId}
            placeholder="选择节点"
            options={nodes.map((n) => ({ value: n.nodeId, label: `${n.hostname} (${n.nodeId})` }))} />
          <Button onClick={() => void refresh()} loading={loading}>刷新</Button>
        </Space>
      }
    >
      {contextHolder}
      <Tabs items={[
        {
          key: "projects", label: "运行时项目",
          children: (
            <>
              <Space style={{ marginBottom: 12 }}>
                <Button type="primary" onClick={() => setProjModalOpen(true)}>新建项目</Button>
                <Typography.Text type="secondary">Node / Python / Go / .NET / Java 项目的创建、启停与自启</Typography.Text>
              </Space>
              <Table sticky scroll={{ y: "calc(100vh - 320px)" }} rowKey="id" size="small" columns={projectColumns} dataSource={projects} loading={loading} pagination={false} locale={{ emptyText: "暂无运行时项目" }} />
            </>
          ),
        },
        {
          key: "guard", label: "进程守护",
          children: (
            <>
              <Space style={{ marginBottom: 12 }}>
                <Button type="primary" onClick={() => setRuleModalOpen(true)}>添加规则</Button>
                <Button onClick={() => void checkGuard()}>立即巡检</Button>
                <Typography.Text type="secondary">进程掉线自动拉起，冷却窗口防重启风暴</Typography.Text>
              </Space>
              <Table sticky scroll={{ y: "calc(100vh - 320px)" }} rowKey="id" size="small" columns={ruleColumns} dataSource={rules} loading={loading} pagination={false} locale={{ emptyText: "暂无环境变量探测规则" }} />
            </>
          ),
        },
      ]} />
      <Modal title="新建运行时项目" open={projModalOpen} onCancel={() => setProjModalOpen(false)}
        onOk={() => void submitProject()} okText="创建" destroyOnHidden width={560}>
        <Form form={projForm} layout="vertical">
          <Form.Item name="id" label="项目 ID" rules={[
            { required: true, message: "请输入项目 ID" },
            { pattern: /^[a-zA-Z0-9_-]+$/, message: "仅字母、数字、短横线、下划线" },
          ]}>
            <Input placeholder="web1" />
          </Form.Item>
          <Form.Item name="name" label="项目名称" rules={[{ required: true, message: "请输入名称" }]}>
            <Input placeholder="官网" />
          </Form.Item>
          <Form.Item name="kind" label="运行时类型" rules={[{ required: true, message: "请选择类型" }]}>
            <Select options={kindOptions} placeholder="选择类型" />
          </Form.Item>
          <Form.Item name="start_cmd" label="启动命令" rules={[{ required: true, message: "请输入启动命令（逗号分隔参数，如 node,server.js）" }]}>
            <Input placeholder="node,server.js" />
          </Form.Item>
          <Form.Item name="work_dir" label="工作目录" rules={[{ required: true, message: "请输入工作目录" }]}>
            <Input placeholder="/srv/web" />
          </Form.Item>
          <Form.Item name="port" label="业务端口（可选，用于在线探测）">
            <InputNumber min={0} max={65535} style={{ width: "100%" }} placeholder="0 表示不探测" />
          </Form.Item>
          <Form.Item name="autostart" label="开机自启" valuePropName="checked" initialValue={false}>
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
      <Modal title="添加守护规则" open={ruleModalOpen} onCancel={() => setRuleModalOpen(false)}
        onOk={() => void submitRule()} okText="保存" destroyOnHidden width={560}>
        <Form form={ruleForm} layout="vertical">
          <Form.Item name="id" label="规则 ID" rules={[
            { required: true, message: "请输入规则 ID" },
            { pattern: /^[a-zA-Z0-9_-]+$/, message: "仅字母、数字、短横线、下划线" },
          ]}>
            <Input placeholder="myapp" />
          </Form.Item>
          <Form.Item name="name" label="规则名称" rules={[{ required: true, message: "请输入名称" }]}>
            <Input placeholder="我的应用" />
          </Form.Item>
          <Form.Item name="match_mode" label="匹配方式" rules={[{ required: true, message: "请选择匹配方式" }]}>
            <Select options={[
              { value: "name", label: "进程名（comm 精确匹配）" },
              { value: "cmdline", label: "命令行（完整 argv 精确匹配）" },
            ]} placeholder="选择匹配方式" />
          </Form.Item>
          <Form.Item name="match" label="匹配目标" rules={[{ required: true, message: "请输入匹配目标" }]}>
            <Input placeholder="如 /usr/bin/sleep,300 或 myapp" />
          </Form.Item>
          <Form.Item name="restart_cmd" label="重启命令" rules={[{ required: true, message: "请输入重启命令（逗号分隔参数，无 shell）" }]}>
            <Input placeholder="/usr/bin/sleep,300" />
          </Form.Item>
          <Form.Item name="cooldown_sec" label="冷却间隔（秒）" initialValue={60}>
            <InputNumber min={1} max={86400} style={{ width: "100%" }} />
          </Form.Item>
        </Form>
      </Modal>
    </Card>
  );
}
