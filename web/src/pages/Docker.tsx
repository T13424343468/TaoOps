import { useCallback, useEffect, useState } from "react";
import { Alert, Button, Card, Form, Input, Modal, Popconfirm, Select, Space, Table, Tag, Typography, message } from "antd";
import { api } from "../api/client";
import { TerminalBlock } from "../components/ui";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

// Docker 管理页（真连 POST /api/nodes/{id}/docker，契约 §6 + backlog A + FR-B3-1~4）。
// 容器生命周期/日志/命令、镜像拉取/删除、镜像加速器配置（daemon.json，
// 改后需重启 Docker 生效）、私有仓库登录（密码仅提交一次，不回显不落审计）；
// FR-B3 扩展：网络 CRUD/容器接入、卷 CRUD/用量统计、Compose 编排（前置检查
// 插件可用性，缺失时回显安装指引）、容器建站（域名→容器端口，站点落网站页统一列表）。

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

interface ContainerRow {
  id: string;
  names: string[];
  image: string;
  state: string;
  status: string;
  ports?: string;
}

interface ImageRow {
  repo: string;
  tag: string;
  id: string;
  size: string;
  created: string;
}

// backlog D1：拉取进度结构化（Output JSON）。
interface PullLayer {
  id: string;
  status: string;
  current_bytes?: number;
  total_bytes?: number;
}

interface PullProgress {
  layers: PullLayer[];
  digest?: string;
  status?: string;
  raw?: string;
}

// FR-B3-1 网络行
interface NetworkRow {
  name: string;
  driver: string;
  scope: string;
}

// FR-B3-2 卷行与用量
interface VolumeRow {
  name: string;
  driver: string;
}

interface VolumeUsageInfo {
  name: string;
  mountpoint: string;
  bytes: number;
  containers: string[];
}

// FR-B3-3 编排：插件检查 / Compose 文件 / 栈（compose ls 原始行）
interface ComposeCheck {
  available: boolean;
  version?: string;
  install_hint?: string;
}

interface ComposeFileRow {
  name: string;
  size: number;
  updated: number;
}

interface StackRow {
  Name?: string;
  Status?: string;
  [k: string]: unknown;
}

// FR-B3-4 容器建站行（来自网站页统一站点列表，source=container）
interface ContainerSiteRow {
  name: string;
  server_name: string;
  proxy_pass: string;
  source?: string;
}

const fmtBytes = (b?: number) => {
  if (b === undefined || b === null) return "-";
  if (b >= 1_000_000_000) return `${(b / 1_000_000_000).toFixed(1)}GB`;
  if (b >= 1_000_000) return `${(b / 1_000_000).toFixed(1)}MB`;
  if (b >= 1_000) return `${(b / 1_000).toFixed(1)}kB`;
  return `${b}B`;
};

async function dockerOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/docker`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 30000, ...req }),
  });
}

// FR-B3-4：容器建站读写网站页统一站点列表（site.manage 通道）。
async function siteOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/site`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 60000, ...req }),
  });
}

const stateTag: Record<string, React.ReactNode> = {
  running: <Tag color="green">运行中</Tag>,
  exited: <Tag color="default">已退出</Tag>,
  paused: <Tag color="orange">已暂停</Tag>,
  restarting: <Tag color="blue">重启中</Tag>,
};

export default function DockerPage() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [nodeId, setNodeId] = useState<string>("");
  const [containers, setContainers] = useState<ContainerRow[]>([]);
  const [images, setImages] = useState<ImageRow[]>([]);
  const [mirrors, setMirrors] = useState<string[]>([]);
  const [registries, setRegistries] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [pullRef, setPullRef] = useState("");
  const [mirrorAddr, setMirrorAddr] = useState("");
  const [logsFor, setLogsFor] = useState<ContainerRow | null>(null);
  const [logsText, setLogsText] = useState("");
  const [execFor, setExecFor] = useState<ContainerRow | null>(null);
  const [execCmd, setExecCmd] = useState("");
  const [execOut, setExecOut] = useState("");
  const [loginForm] = Form.useForm();
  const [msg, contextHolder] = message.useMessage();
  // backlog D1：拉取进度结构化展示。
  const [pullProgress, setPullProgress] = useState<PullProgress | null>(null);
  // FR-B3-1~4 扩展状态。
  const [networks, setNetworks] = useState<NetworkRow[]>([]);
  const [volumes, setVolumes] = useState<VolumeRow[]>([]);
  const [compose, setCompose] = useState<ComposeCheck | null>(null);
  const [stacks, setStacks] = useState<StackRow[]>([]);
  const [composeFiles, setComposeFiles] = useState<ComposeFileRow[]>([]);
  const [containerSites, setContainerSites] = useState<ContainerSiteRow[]>([]);
  const [netForm, setNetForm] = useState({ name: "", driver: "bridge", subnet: "" });
  const [volName, setVolName] = useState("");
  const [volDriver, setVolDriver] = useState("");
  const [usage, setUsage] = useState<VolumeUsageInfo | null>(null);
  const [composeName, setComposeName] = useState("");
  const [composeContent, setComposeContent] = useState("");
  const [stackForm, setStackForm] = useState({ project: "", file: "" });
  const [stackOut, setStackOut] = useState("");
  const [siteForm, setSiteForm] = useState({ name: "", domains: "", container: "", port: 80 });

  const loadNodes = useCallback(async () => {
    const list = await api<NodeView[]>("/api/nodes");
    setNodes(list);
    setNodeId((cur) => cur || list[0]?.nodeId || "");
  }, []);

  const loadAll = useCallback(async (id: string) => {
    if (!id) return;
    try {
      const [c, i, ml, rg, nl, vl, cc, cl, cf, sites] = await Promise.all([
        dockerOp(id, { op: "list" }),
        dockerOp(id, { op: "image_list" }),
        dockerOp(id, { op: "mirror_list" }),
        dockerOp(id, { op: "registry_list" }),
        dockerOp(id, { op: "network_list" }),
        dockerOp(id, { op: "volume_list" }),
        dockerOp(id, { op: "compose_check" }),
        dockerOp(id, { op: "compose_list" }).catch(() => null),
        dockerOp(id, { op: "compose_files" }),
        siteOp(id, { op: "list" }).catch(() => null),
      ]);
      const parse = <T,>(r: CmdOutcome | null, key: string): T[] => {
        if (!r || r.exit_code !== 0) return [];
        try {
          const o = JSON.parse(r.output) as Record<string, T[]>;
          return o[key] ?? [];
        } catch { return []; }
      };
      setContainers(parse<ContainerRow>(c, "containers"));
      setImages(parse<ImageRow>(i, "images"));
      setMirrors(parse<string>(ml, "mirrors"));
      setRegistries(parse<string>(rg, "registries"));
      setNetworks(parse<NetworkRow>(nl, "networks"));
      setVolumes(parse<VolumeRow>(vl, "volumes"));
      setComposeFiles(parse<ComposeFileRow>(cf, "files"));
      // compose_check：不可用时 exit_code=1，Output 仍为结构化 JSON（含安装指引）。
      try {
        setCompose(JSON.parse(cc.output) as ComposeCheck);
      } catch {
        setCompose(null);
      }
      // compose ls 原始输出为 JSON 数组（旧版为行式 JSON，解析失败降级为空）。
      try {
        const parsed = JSON.parse(cl?.output ?? "[]") as StackRow[];
        setStacks(Array.isArray(parsed) ? parsed : []);
      } catch {
        setStacks([]);
      }
      // 容器建站：来源标记「容器」的站点来自网站页统一列表（FR-B3-4 单一真相）。
      try {
        const all = parse<ContainerSiteRow>(sites, "sites");
        setContainerSites(all.filter((s) => s.source === "container"));
      } catch {
        setContainerSites([]);
      }
    } catch (e) {
      msg.error(`加载 Docker 数据失败：${(e as Error).message}`);
    }
  }, [msg]);

  useEffect(() => { void loadNodes(); }, [loadNodes]);
  useEffect(() => { void loadAll(nodeId); }, [nodeId, loadAll]);
  // 同型隐患修复（老板令 2026-12-04「必须修」）：切回页签重拉容器与站点。
  const refreshDocker = useCallback(() => { void loadNodes(); if (nodeId) void loadAll(nodeId); }, [loadNodes, loadAll, nodeId]);
  useRefreshOnTabActivate("/docker", refreshDocker);

  const run = async (req: Record<string, unknown>, ok: string) => {
    if (!nodeId) { msg.warning("先选择节点"); return; }
    setBusy(true);
    try {
      const r = await dockerOp(nodeId, req);
      if (r.exit_code !== 0) { msg.error(r.output); return false; }
      msg.success(ok);
      await loadAll(nodeId);
      return true;
    } catch (e) {
      msg.error(`操作失败：${(e as Error).message}`);
      return false;
    } finally {
      setBusy(false);
    }
  };

  const showLogs = async (c: ContainerRow) => {
    setLogsFor(c);
    setLogsText("加载中…");
    const name = c.names[0] ?? c.id;
    const r = await dockerOp(nodeId, { op: "logs", name, tail: 200 });
    setLogsText(r.exit_code === 0 ? r.output : r.output || "读取失败");
  };

  const runExec = async () => {
    if (!execFor || !execCmd.trim()) return;
    setExecOut("执行中…");
    const r = await dockerOp(nodeId, { op: "terminal", name: execFor.names[0] ?? execFor.id, command: execCmd });
    setExecOut(r.exit_code === 0 ? r.output : `${r.output}\n（退出码 ${r.exit_code}）`);
  };

  const addMirror = async () => {
    const addr = mirrorAddr.trim();
    if (!addr) return;
    if (await run({ op: "mirror_add", addr }, "加速器已写入（重启 Docker 后生效）")) setMirrorAddr("");
  };

  const login = async (values: { registry?: string; username: string; password: string }) => {
    const ok = await run({ op: "registry_login", registry: values.registry ?? "", username: values.username, password: values.password }, "登录成功");
    if (ok) loginForm.resetFields();
  };

  const name = (c: ContainerRow) => c.names[0] ?? c.id;

  return (
    <div>
      {contextHolder}
      <Typography.Title level={4}>Docker 管理</Typography.Title>
      <Space style={{ marginBottom: 12 }}>
        <Select
          style={{ minWidth: 220 }}
          value={nodeId || undefined}
          onChange={setNodeId}
          placeholder="选择节点"
          options={nodes.map((n) => ({ value: n.nodeId, label: n.hostname }))}
        />
      </Space>

      <Card size="small" title="容器" style={{ marginBottom: 12 }}>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey={(r: ContainerRow) => r.id + (r.names[0] ?? "")}
          size="small"
          pagination={false}
          dataSource={containers}
          locale={{ emptyText: "暂无容器" }}
          columns={[
            { title: "名称", dataIndex: "names", render: (v: string[]) => v[0] ?? "-" },
            { title: "镜像", dataIndex: "image" },
            { title: "状态", dataIndex: "state", render: (v: string) => stateTag[v] ?? v },
            { title: "详情", dataIndex: "status" },
            { title: "端口", dataIndex: "ports", render: (v: string) => v || "-" },
            {
              title: "操作",
              render: (_: unknown, c: ContainerRow) => (
                <Space wrap size={0}>
                  <Button size="small" type="link" disabled={busy} onClick={() => run({ op: "start", name: name(c) }, "已启动")}>启动</Button>
                  <Button size="small" type="link" disabled={busy} onClick={() => run({ op: "stop", name: name(c) }, "已停止")}>停止</Button>
                  <Button size="small" type="link" disabled={busy} onClick={() => run({ op: "restart", name: name(c) }, "已重启")}>重启</Button>
                  <Button size="small" type="link" onClick={() => void showLogs(c)}>日志</Button>
                  <Button size="small" type="link" onClick={() => { setExecFor(c); setExecCmd(""); setExecOut(""); }}>命令</Button>
                </Space>
              ),
            },
          ]}
        />
      </Card>

      <Card size="small" title="镜像" style={{ marginBottom: 12 }}>
        <Space style={{ marginBottom: 8 }} wrap>
          <Input
            style={{ width: 320 }}
            placeholder="镜像名，如 nginx:stable"
            value={pullRef}
            onChange={(e) => setPullRef(e.target.value)}
          />
          <Button type="primary" disabled={busy || !pullRef.trim()} onClick={async () => {
            setPullProgress(null);
            if (!nodeId) { msg.warning("先选择节点"); return; }
            setBusy(true);
            try {
              const r = await dockerOp(nodeId, { op: "image_pull", ref: pullRef.trim() });
              if (r.exit_code !== 0) { msg.error(r.output); return; }
              // backlog D1：Output 为结构化进度 JSON；旧版 Agent 原文输出降级为 raw 展示。
              try {
                const parsed = JSON.parse(r.output) as PullProgress;
                setPullProgress(Array.isArray(parsed?.layers) ? parsed : { layers: [], raw: r.output, status: "拉取完成" });
              } catch {
                setPullProgress({ layers: [], raw: r.output, status: "拉取完成" });
              }
              msg.success("拉取完成");
              await loadAll(nodeId);
            } catch (e) {
              msg.error(`操作失败：${(e as Error).message}`);
            } finally { setBusy(false); }
          }}>拉取</Button>
        </Space>
        {pullProgress && (
          <Alert
            style={{ marginTop: 8 }}
            type="success"
            showIcon
            message={`拉取进度：${pullProgress.status || "完成"}（${pullProgress.layers.length} 层）`}
            description={
              <div>
                <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
                  rowKey="id"
                  size="small"
                  pagination={false}
                  dataSource={pullProgress.layers}
                  locale={{ emptyText: "暂无数据" }}
                  columns={[
                    { title: "层", dataIndex: "id" },
                    { title: "状态", dataIndex: "status" },
                    {
                      title: "进度",
                      render: (_, l: PullLayer) =>
                        l.total_bytes ? `${fmtBytes(l.current_bytes)} / ${fmtBytes(l.total_bytes)}` : "-",
                    },
                  ]}
                />
                {pullProgress.digest && <Typography.Text type="secondary">Digest: {pullProgress.digest}</Typography.Text>}
              </div>
            }
          />
        )}
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey={(r: ImageRow) => r.id + r.repo + r.tag}
          size="small"
          pagination={false}
          dataSource={images}
          locale={{ emptyText: "暂无数据" }}
          columns={[
            { title: "仓库", dataIndex: "repo" },
            { title: "标签", dataIndex: "tag" },
            { title: "ID", dataIndex: "id" },
            { title: "大小", dataIndex: "size" },
            { title: "创建时间", dataIndex: "created" },
            {
              title: "操作",
              render: (_: unknown, r: ImageRow) => (
                <Popconfirm title={`删除镜像 ${r.repo}:${r.tag}？`} onConfirm={() => run({ op: "image_remove", ref: `${r.repo}:${r.tag}` }, "已删除")}>
                  <Button size="small" type="link" danger disabled={busy}>删除</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
      </Card>

      <Card size="small" title="镜像加速器" style={{ marginBottom: 12 }}>
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 8 }}
          message="写入 /etc/docker/daemon.json（自动备份原文件）；改完点「重启 Docker」生效，运行中的容器会按重启策略自动拉起。"
        />
        <Space style={{ marginBottom: 8 }} wrap>
          {mirrors.length === 0 && <Typography.Text type="secondary">未配置加速器</Typography.Text>}
          {mirrors.map((m) => (
            <Tag key={m} closable onClose={() => run({ op: "mirror_remove", addr: m }, "已移除（重启 Docker 后生效）")}>{m}</Tag>
          ))}
        </Space>
        <Space wrap>
          <Input
            style={{ width: 360 }}
            placeholder="加速地址，如 https://docker.m.daocloud.io"
            value={mirrorAddr}
            onChange={(e) => setMirrorAddr(e.target.value)}
          />
          <Button disabled={busy || !mirrorAddr.trim()} onClick={addMirror}>添加</Button>
          <Popconfirm title="重启 Docker 守护进程？运行中的容器会按重启策略自动拉起。" onConfirm={() => run({ op: "daemon_restart" }, "Docker 已重启")}>
            <Button danger disabled={busy}>重启 Docker</Button>
          </Popconfirm>
        </Space>
      </Card>

      <Card size="small" title="私有仓库">
        <Space style={{ marginBottom: 8 }} wrap>
          {registries.length === 0 && <Typography.Text type="secondary">未登录任何仓库</Typography.Text>}
          {registries.map((r) => (
            <Tag key={r}>{r}</Tag>
          ))}
        </Space>
        <Form form={loginForm} layout="inline" onFinish={login} style={{ flexWrap: "wrap", rowGap: 8 }}>
          <Form.Item name="registry" rules={[{ pattern: /^[a-zA-Z0-9][a-zA-Z0-9._-]*(:[0-9]+)?(\/[a-zA-Z0-9._/-]+)?$/, message: "仓库地址格式不对" }]}>
            <Input style={{ width: 240 }} placeholder="仓库地址（留空为 Docker Hub）" />
          </Form.Item>
          <Form.Item name="username" rules={[{ required: true, message: "填用户名" }]}>
            <Input style={{ width: 160 }} placeholder="用户名" autoComplete="off" />
          </Form.Item>
          <Form.Item name="password" rules={[{ required: true, message: "填密码" }]}>
            <Input.Password style={{ width: 200 }} placeholder="密码（仅提交一次）" autoComplete="new-password" />
          </Form.Item>
          <Form.Item>
            <Button type="primary" htmlType="submit" disabled={busy}>登录</Button>
          </Form.Item>
        </Form>
        {registries.length > 0 && (
          <Popconfirm title="退出登录会删除该仓库的保存凭据，确认？" onConfirm={() => run({ op: "registry_logout", registry: registries[registries.length - 1] }, "已退出登录")}>
            <Button size="small" type="link" danger disabled={busy}>退出最近登录的仓库</Button>
          </Popconfirm>
        )}
      </Card>

      <Card size="small" title="网络（FR-B3-1）" style={{ marginBottom: 12 }}>
        <Space style={{ marginBottom: 8 }} wrap>
          <Input
            style={{ width: 180 }}
            placeholder="网络名，如 app-net"
            value={netForm.name}
            onChange={(e) => setNetForm({ ...netForm, name: e.target.value })}
          />
          <Select
            style={{ width: 120 }}
            value={netForm.driver}
            onChange={(v) => setNetForm({ ...netForm, driver: v })}
            options={["bridge", "overlay", "macvlan", "host", "none"].map((d) => ({ value: d, label: d }))}
          />
          <Input
            style={{ width: 200 }}
            placeholder="子网（可选，如 172.28.0.0/16）"
            value={netForm.subnet}
            onChange={(e) => setNetForm({ ...netForm, subnet: e.target.value })}
          />
          <Button
            type="primary"
            disabled={busy || !netForm.name.trim()}
            onClick={async () => {
              if (await run({ op: "network_create", name: netForm.name.trim(), driver: netForm.driver, subnet: netForm.subnet.trim() }, "网络已创建"))
                setNetForm({ name: "", driver: "bridge", subnet: "" });
            }}
          >创建</Button>
        </Space>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey="name"
          size="small"
          pagination={false}
          dataSource={networks}
          locale={{ emptyText: "暂无数据" }}
          columns={[
            { title: "网络名", dataIndex: "name" },
            { title: "驱动", dataIndex: "driver" },
            { title: "作用域", dataIndex: "scope" },
            {
              title: "操作",
              render: (_: unknown, n: NetworkRow) => (
                <Popconfirm title={`删除网络 ${n.name}？`} onConfirm={() => run({ op: "network_remove", name: n.name }, "网络已删除")}>
                  <Button size="small" type="link" danger disabled={busy}>删除</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
        <Space style={{ marginTop: 8 }} wrap>
          <Typography.Text type="secondary">容器接入：</Typography.Text>
          <Select
            style={{ minWidth: 160 }}
            placeholder="网络"
            value={undefined}
            onChange={(net) => {
              const c = containers[0];
              if (c) void run({ op: "network_connect", name: net, container: name(c) }, "容器已接入网络");
            }}
            options={networks.map((n) => ({ value: n.name, label: n.name }))}
          />
          <Select
            style={{ minWidth: 160 }}
            placeholder="断开（选网络，容器取首个）"
            value={undefined}
            onChange={(net) => {
              const c = containers[0];
              if (c) void run({ op: "network_disconnect", name: net, container: name(c) }, "容器已断开网络");
            }}
            options={networks.map((n) => ({ value: n.name, label: n.name }))}
          />
        </Space>
      </Card>

      <Card size="small" title="存储卷（FR-B3-2）" style={{ marginBottom: 12 }}>
        <Space style={{ marginBottom: 8 }} wrap>
          <Input
            style={{ width: 200 }}
            placeholder="卷名，如 app-data"
            value={volName}
            onChange={(e) => setVolName(e.target.value)}
          />
          <Input
            style={{ width: 140 }}
            placeholder="驱动（可选，local）"
            value={volDriver}
            onChange={(e) => setVolDriver(e.target.value)}
          />
          <Button
            type="primary"
            disabled={busy || !volName.trim()}
            onClick={async () => {
              if (await run({ op: "volume_create", name: volName.trim(), driver: volDriver.trim() }, "卷已创建")) {
                setVolName("");
                setVolDriver("");
              }
            }}
          >创建</Button>
        </Space>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey="name"
          size="small"
          pagination={false}
          dataSource={volumes}
          locale={{ emptyText: "暂无数据" }}
          columns={[
            { title: "卷名", dataIndex: "name" },
            { title: "驱动", dataIndex: "driver" },
            {
              title: "操作",
              render: (_: unknown, v: VolumeRow) => (
                <Space size={0}>
                  <Button
                    size="small"
                    type="link"
                    disabled={busy}
                    onClick={async () => {
                      const r = await dockerOp(nodeId, { op: "volume_usage", name: v.name });
                      if (r.exit_code === 0) {
                        try { setUsage(JSON.parse(r.output) as VolumeUsageInfo); } catch { msg.error("用量解析失败"); }
                      } else {
                        msg.error(r.output);
                      }
                    }}
                  >用量</Button>
                  <Popconfirm title={`删除卷 ${v.name}？`} onConfirm={() => run({ op: "volume_remove", name: v.name }, "卷已删除")}>
                    <Button size="small" type="link" danger disabled={busy}>删除</Button>
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
        {usage && (
          <Alert
            style={{ marginTop: 8 }}
            type="info"
            showIcon
            message={`卷 ${usage.name} 用量：${fmtBytes(usage.bytes)}（挂载于 ${usage.mountpoint}）`}
            description={`使用中的容器：${usage.containers.length ? usage.containers.join("、") : "无"}`}
            closable
            onClose={() => setUsage(null)}
          />
        )}
      </Card>

      <Card size="small" title="容器编排 Compose（FR-B3-3）" style={{ marginBottom: 12 }}>
        {compose && !compose.available && (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 8 }}
            message="宿主机未安装 docker compose 插件"
            description={<pre style={{ whiteSpace: "pre-wrap", fontSize: 12, margin: 0 }}>{compose.install_hint}</pre>}
          />
        )}
        {compose?.available && (
          <Typography.Text type="secondary" style={{ display: "block", marginBottom: 8 }}>
            compose 插件可用：{compose.version}
          </Typography.Text>
        )}
        <Space style={{ marginBottom: 8 }} wrap>
          <Input
            style={{ width: 180 }}
            placeholder="文件名，如 app.yml"
            value={composeName}
            onChange={(e) => setComposeName(e.target.value)}
          />
          <Input
            style={{ width: 420 }}
            placeholder="粘贴 compose 文件内容（保存时自动 base64 过桥）"
            value={composeContent}
            onChange={(e) => setComposeContent(e.target.value)}
          />
          <Button
            type="primary"
            disabled={busy || !composeName.trim() || !composeContent.trim()}
            onClick={async () => {
              const b64 = btoa(unescape(encodeURIComponent(composeContent)));
              if (await run({ op: "compose_save", name: composeName.trim(), content_b64: b64 }, "Compose 文件已保存")) {
                setComposeName("");
                setComposeContent("");
              }
            }}
          >保存文件</Button>
        </Space>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey="name"
          size="small"
          pagination={false}
          dataSource={composeFiles}
          locale={{ emptyText: "暂无数据" }}
          columns={[
            { title: "文件", dataIndex: "name" },
            { title: "大小", dataIndex: "size", render: (v: number) => fmtBytes(v) },
            {
              title: "操作",
              render: (_: unknown, f: ComposeFileRow) => (
                <Popconfirm title={`删除 ${f.name}？`} onConfirm={() => run({ op: "compose_delete", name: f.name }, "已删除")}>
                  <Button size="small" type="link" danger disabled={busy}>删除</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
        <Space style={{ marginTop: 8 }} wrap>
          <Input
            style={{ width: 160 }}
            placeholder="项目名，如 web"
            value={stackForm.project}
            onChange={(e) => setStackForm({ ...stackForm, project: e.target.value })}
          />
          <Select
            style={{ minWidth: 180 }}
            placeholder="选择 compose 文件"
            value={stackForm.file || undefined}
            onChange={(f) => setStackForm({ ...stackForm, file: f })}
            options={composeFiles.map((f) => ({ value: f.name, label: f.name }))}
          />
          <Button
            type="primary"
            disabled={busy || !stackForm.project.trim() || !stackForm.file}
            onClick={() => run({ op: "compose_up", project: stackForm.project.trim(), file: stackForm.file }, "栈已启动")}
          >启动栈</Button>
          <Popconfirm title={`停止栈 ${stackForm.project}？`} onConfirm={() => run({ op: "compose_down", project: stackForm.project.trim(), file: stackForm.file }, "栈已停止")}>
            <Button danger disabled={busy || !stackForm.project.trim() || !stackForm.file}>停止栈</Button>
          </Popconfirm>
          <Button
            disabled={busy || !stackForm.project.trim() || !stackForm.file}
            onClick={async () => {
              const r = await dockerOp(nodeId, { op: "compose_ps", project: stackForm.project.trim(), file: stackForm.file });
              setStackOut(r.exit_code === 0 ? r.output : r.output || "查询失败");
            }}
          >栈状态</Button>
          <Button
            disabled={busy || !stackForm.project.trim() || !stackForm.file}
            onClick={async () => {
              const r = await dockerOp(nodeId, { op: "compose_logs", project: stackForm.project.trim(), file: stackForm.file, tail: 200 });
              setStackOut(r.exit_code === 0 ? r.output : r.output || "读取失败");
            }}
          >栈日志</Button>
        </Space>
        {stacks.length > 0 && (
          <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
            rowKey={(r: StackRow) => String(r.Name ?? JSON.stringify(r))}
            size="small"
            pagination={false}
            style={{ marginTop: 8 }}
            dataSource={stacks}
            locale={{ emptyText: "暂无容器" }}
            columns={[
              { title: "栈", render: (_: unknown, r: StackRow) => r.Name ?? "-" },
              { title: "状态", render: (_: unknown, r: StackRow) => r.Status ?? "-" },
            ]}
          />
        )}
        {stackOut && <div style={{ marginTop: 8 }}><TerminalBlock text={stackOut} /></div>}
      </Card>

      <Card size="small" title="Docker 建站（FR-B3-4）" style={{ marginBottom: 12 }}>
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 8 }}
          message="域名→容器端口映射：生成站点配置进网站页统一列表（来源标记「容器」），证书与调优能力同样生效，不另设第二套站点真相。"
        />
        <Space style={{ marginBottom: 8 }} wrap>
          <Input
            style={{ width: 140 }}
            placeholder="站点名，如 blog"
            value={siteForm.name}
            onChange={(e) => setSiteForm({ ...siteForm, name: e.target.value })}
          />
          <Input
            style={{ width: 260 }}
            placeholder="域名，如 blog.example.com"
            value={siteForm.domains}
            onChange={(e) => setSiteForm({ ...siteForm, domains: e.target.value })}
          />
          <Input
            style={{ width: 160 }}
            placeholder="容器名，如 web"
            value={siteForm.container}
            onChange={(e) => setSiteForm({ ...siteForm, container: e.target.value })}
          />
          <Input
            style={{ width: 120 }}
            placeholder="容器端口，如 8080"
            value={siteForm.port || ""}
            onChange={(e) => setSiteForm({ ...siteForm, port: Number(e.target.value) || 0 })}
          />
          <Button
            type="primary"
            disabled={busy || !siteForm.name.trim() || !siteForm.domains.trim() || !siteForm.container.trim()}
            onClick={async () => {
              if (await run({ op: "site_map", name: siteForm.name.trim(), domains: siteForm.domains.trim(), container: siteForm.container.trim(), port: siteForm.port }, "容器站点已映射（见网站页）"))
                setSiteForm({ name: "", domains: "", container: "", port: 80 });
            }}
          >映射</Button>
        </Space>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey="name"
          size="small"
          pagination={false}
          dataSource={containerSites}
          locale={{ emptyText: "暂无数据" }}
          columns={[
            { title: "站点名", dataIndex: "name" },
            { title: "域名", dataIndex: "server_name", ellipsis: true },
            { title: "反代目标", dataIndex: "proxy_pass", ellipsis: true },
            {
              title: "来源",
              render: () => <Tag color="blue">容器</Tag>,
            },
            {
              title: "操作",
              render: (_: unknown, s: ContainerSiteRow) => (
                <Popconfirm title={`解除映射 ${s.name}？`} onConfirm={() => run({ op: "site_unmap", name: s.name }, "已解除映射")}>
                  <Button size="small" type="link" danger disabled={busy}>解除映射</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
      </Card>

      <Modal
        title={`容器日志：${logsFor?.names[0] ?? ""}`}
        open={!!logsFor}
        onCancel={() => setLogsFor(null)}
        footer={null}
        width={860}
      >
        <TerminalBlock text={logsText} maxHeight={420} />
      </Modal>

      <Modal
        title={`容器内执行命令：${execFor?.names[0] ?? ""}`}
        open={!!execFor}
        onCancel={() => setExecFor(null)}
        footer={null}
        width={760}
      >
        <Space.Compact style={{ width: "100%", marginBottom: 8 }}>
          <Input
            value={execCmd}
            onChange={(e) => setExecCmd(e.target.value)}
            placeholder="如 ls /app"
            onPressEnter={() => void runExec()}
          />
          <Button type="primary" disabled={busy || !execCmd.trim()} onClick={() => void runExec()}>执行</Button>
        </Space.Compact>
        {execOut && <TerminalBlock text={execOut} maxHeight={360} />}
      </Modal>
    </div>
  );
}
