import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Input, Select, Space, Switch, Table, Tag, Typography, message } from "antd";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";
import {
  ApiOutlined,
  BookOutlined,
  DeleteOutlined,
  PlayCircleOutlined,
  SafetyCertificateOutlined,
  ReloadOutlined,
  ThunderboltOutlined,
} from "@ant-design/icons";
import { api, wsUrl } from "../api/client";

// Real WebSocket terminal: /ws/agent/{nodeId}/terminal (protocol contract §1).
// FR-B7-1 会话录像审计：录像列表 / 分页回放（asciicast v2 按时间轴渲染）/
// 完整性校验，走 /api/nodes/{id}/term/recordings*（回放只读，GET 口径）。
// FR-B7-3 端口转发 / FR-B7-4 命令库：走 /api/nodes/{id}/term/ext（TermPolicy 分级）。

// 统一扩展操作入口：op + 可选字段，与中控 TermExtRequest / 被控端 term.manage 对齐。
async function termExt(nodeId: string, fields: Record<string, string | undefined>): Promise<CmdOutcome> {
  const body: Record<string, unknown> = { ...fields };
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/term/ext`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
}

interface CmdOutcome {
  exit_code: number;
  output: string;
  request_id: string;
}

interface RecEntry {
  id: string;
  session: string;
  container?: string;
  file: string;
  created_ms: number;
  closed_ms?: number;
  events: number;
  bytes: number;
  sha256?: string;
}

interface ReplayPage {
  total: number;
  size: number;
  data_b64: string;
  sha256: string;
}

interface CastEvent {
  time: number;
  event_type: string;
  event_data: string;
}

// FR-B7-3 端口转发规则状态（被控端 PortFwdStatus 原样过桥）。
interface PfStatus {
  id: string;
  name: string;
  mode: string; // local | remote
  listen_addr: string;
  target_addr: string;
  enabled: boolean;
  running: boolean;
  last_err?: string;
}

// FR-B7-4 命令库片段（被控端 Snippet 原样过桥）。
interface SnippetEntry {
  id: string;
  name: string;
  command: string;
  description?: string;
  tags?: string;
  created_at: number;
}

async function fetchRecordings(nodeId: string): Promise<RecEntry[]> {
  const res = await api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/term/recordings`);
  if (res.exit_code !== 0) throw new Error(res.output || "rec_list failed");
  return JSON.parse(res.output) as RecEntry[];
}

function b64ToText(b64: string): string {
  const bin = atob(b64);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return new TextDecoder().decode(bytes);
}

// 分页拉全量回放数据（length=0 走被控端单页上限，直到取满 total）。
async function fetchReplay(nodeId: string, recId: string): Promise<{ text: string; sha256: string }> {
  let offset = 0;
  let sha256 = "";
  let text = "";
  for (let guard = 0; guard < 1000; guard++) {
    const res = await api<CmdOutcome>(
      `/api/nodes/${encodeURIComponent(nodeId)}/term/recordings/${encodeURIComponent(recId)}/replay?offset=${offset}&length=0`,
    );
    if (res.exit_code !== 0) throw new Error(res.output || "rec_read failed");
    const page = JSON.parse(res.output) as ReplayPage;
    text += b64ToText(page.data_b64);
    sha256 = page.sha256;
    offset += page.size;
    if (offset >= page.total) return { text, sha256 };
  }
  throw new Error("replay paging exceeded guard");
}

async function verifyRecording(nodeId: string, recId: string): Promise<{ ok: boolean; reason: string }> {
  const res = await api<CmdOutcome>(
    `/api/nodes/${encodeURIComponent(nodeId)}/term/recordings/${encodeURIComponent(recId)}/verify`,
  );
  const parsed = JSON.parse(res.output) as { ok: boolean; reason: string };
  return parsed;
}

// 解析 asciicast v2：首行 header，其余为输出事件（按 time 升序即时间轴）。
export function parseCast(text: string): { events: CastEvent[]; error?: string } {
  const lines = text.split("\n");
  if (lines.length === 0 || lines[0].trim() === "") return { events: [], error: "空录像" };
  try {
    const header = JSON.parse(lines[0]);
    if (header.version !== 2) return { events: [], error: `不支持的版本 ${header.version}` };
  } catch {
    return { events: [], error: "头行损坏" };
  }
  const events: CastEvent[] = [];
  for (let i = 1; i < lines.length; i++) {
    if (lines[i].trim() === "") continue;
    try {
      const ev = JSON.parse(lines[i]) as CastEvent;
      if (typeof ev.event_data === "string") events.push(ev);
    } catch {
      return { events, error: `第 ${i + 1} 行损坏` };
    }
  }
  return { events };
}

export default function TermPage() {
  // 缺陷②修复（老板令 2026-12-03）：节点下拉接真实 /api/nodes，替换 mockNodes() 硬编码假数据。
  const [nodes, setNodes] = useState<{ nodeId: string; hostname: string }[]>([]);
  const [nodeId, setNodeId] = useState("");
  const loadNodes = useCallback(() => {
    api<{ nodeId: string; hostname: string }[]>("/api/nodes")
      .then((list) => {
        setNodes(list);
        setNodeId((cur) => cur || list[0]?.nodeId || "");
      })
      .catch(() => setNodes([]));
  }, []);
  useEffect(() => { loadNodes(); }, [loadNodes]);
  // 同型隐患修复（老板令 2026-12-04「必须修」）：切回页签重拉节点列表（保留当前选中）。
  useRefreshOnTabActivate("/term", loadNodes);
  const [lines, setLines] = useState<string[]>([]);
  const [input, setInput] = useState("");
  const [connected, setConnected] = useState(false);
  const wsRef = useRef<WebSocket | null>(null);
  const boxRef = useRef<HTMLDivElement>(null);

  // FR-B7-1 录像区状态
  const [recs, setRecs] = useState<RecEntry[]>([]);
  const [recLoading, setRecLoading] = useState(false);
  const [replay, setReplay] = useState<{ id: string; events: CastEvent[]; error?: string } | null>(null);
  const [replayLoading, setReplayLoading] = useState(false);
  const [verified, setVerified] = useState<Record<string, { ok: boolean; reason: string }>>({});

  // FR-B7-3 端口转发区状态
  const [pfRules, setPfRules] = useState<PfStatus[]>([]);
  const [pfLoading, setPfLoading] = useState(false);
  const [pfName, setPfName] = useState("");
  const [pfMode, setPfMode] = useState("local");
  const [pfListen, setPfListen] = useState("");
  const [pfTarget, setPfTarget] = useState("");
  const [pfBusy, setPfBusy] = useState(false);

  const loadPfRules = useCallback(async () => {
    setPfLoading(true);
    try {
      const res = await termExt(nodeId, { op: "pf_status" });
      if (res.exit_code !== 0) throw new Error(res.output || "pf_status failed");
      setPfRules(JSON.parse(res.output) as PfStatus[]);
    } catch (e) {
      message.error(`端口转发状态获取失败：${(e as Error).message}`);
    } finally {
      setPfLoading(false);
    }
  }, [nodeId]);

  const addPfRule = async () => {
    if (!pfName.trim() || !pfListen.trim() || !pfTarget.trim()) {
      message.warning("名称、监听地址、目标地址均必填");
      return;
    }
    setPfBusy(true);
    try {
      const res = await termExt(nodeId, {
        op: "pf_add", name: pfName.trim(), mode: pfMode, listen: pfListen.trim(), target: pfTarget.trim(),
      });
      if (res.exit_code !== 0) throw new Error(res.output || "pf_add failed");
      message.success("转发规则已添加");
      setPfName(""); setPfListen(""); setPfTarget("");
      await loadPfRules();
    } catch (e) {
      message.error(`添加失败：${(e as Error).message}`);
    } finally {
      setPfBusy(false);
    }
  };

  const togglePfRule = async (id: string, enabled: boolean) => {
    try {
      const res = await termExt(nodeId, { op: "pf_set", id, enabled: String(enabled) });
      if (res.exit_code !== 0) throw new Error(res.output || "pf_set failed");
      await loadPfRules();
    } catch (e) {
      message.error(`启停失败：${(e as Error).message}`);
    }
  };

  const removePfRule = async (id: string) => {
    try {
      const res = await termExt(nodeId, { op: "pf_remove", id });
      if (res.exit_code !== 0) throw new Error(res.output || "pf_remove failed");
      message.success("转发规则已删除");
      await loadPfRules();
    } catch (e) {
      message.error(`删除失败：${(e as Error).message}`);
    }
  };

  // FR-B7-4 命令库区状态
  const [snips, setSnips] = useState<SnippetEntry[]>([]);
  const [snipLoading, setSnipLoading] = useState(false);
  const [snipName, setSnipName] = useState("");
  const [snipCommand, setSnipCommand] = useState("");
  const [snipDesc, setSnipDesc] = useState("");
  const [snipTags, setSnipTags] = useState("");
  const [snipEditing, setSnipEditing] = useState<string | null>(null); // 编辑中的片段 id
  const [snipBusy, setSnipBusy] = useState(false);
  const [runOutput, setRunOutput] = useState<{ id: string; code: number; text: string } | null>(null);
  const [runBusy, setRunBusy] = useState(false);

  const loadSnips = useCallback(async () => {
    setSnipLoading(true);
    try {
      const res = await termExt(nodeId, { op: "cmd_list" });
      if (res.exit_code !== 0) throw new Error(res.output || "cmd_list failed");
      setSnips(JSON.parse(res.output) as SnippetEntry[]);
    } catch (e) {
      message.error(`命令库获取失败：${(e as Error).message}`);
    } finally {
      setSnipLoading(false);
    }
  }, [nodeId]);

  const saveSnip = async () => {
    if (!snipName.trim() || !snipCommand.trim()) {
      message.warning("名称与命令均必填");
      return;
    }
    setSnipBusy(true);
    try {
      const fields: Record<string, string | undefined> = {
        name: snipName.trim(), command: snipCommand, description: snipDesc.trim(), tags: snipTags.trim(),
      };
      const res = snipEditing
        ? await termExt(nodeId, { op: "cmd_update", id: snipEditing, ...fields })
        : await termExt(nodeId, { op: "cmd_add", ...fields });
      if (res.exit_code !== 0) throw new Error(res.output || "cmd save failed");
      message.success(snipEditing ? "片段已更新" : "片段已添加");
      setSnipName(""); setSnipCommand(""); setSnipDesc(""); setSnipTags(""); setSnipEditing(null);
      await loadSnips();
    } catch (e) {
      message.error(`保存失败：${(e as Error).message}`);
    } finally {
      setSnipBusy(false);
    }
  };

  const editSnip = (s: SnippetEntry) => {
    setSnipEditing(s.id);
    setSnipName(s.name);
    setSnipCommand(s.command);
    setSnipDesc(s.description ?? "");
    setSnipTags(s.tags ?? "");
  };

  const removeSnip = async (id: string) => {
    try {
      const res = await termExt(nodeId, { op: "cmd_remove", id });
      if (res.exit_code !== 0) throw new Error(res.output || "cmd_remove failed");
      message.success("片段已删除");
      if (snipEditing === id) setSnipEditing(null);
      await loadSnips();
    } catch (e) {
      message.error(`删除失败：${(e as Error).message}`);
    }
  };

  const runSnip = async (s: SnippetEntry) => {
    setRunBusy(true);
    try {
      const res = await termExt(nodeId, { op: "cmd_run", id: s.id });
      setRunOutput({ id: s.id, code: res.exit_code, text: res.output || "(无输出)" });
      if (res.exit_code !== 0) message.warning(`命令退出码 ${res.exit_code}`);
    } catch (e) {
      message.error(`运行失败：${(e as Error).message}`);
    } finally {
      setRunBusy(false);
    }
  };

  const loadRecordings = useCallback(async () => {
    setRecLoading(true);
    try {
      setRecs(await fetchRecordings(nodeId));
    } catch (e) {
      message.error(`录像列表获取失败：${(e as Error).message}`);
    } finally {
      setRecLoading(false);
    }
  }, [nodeId]);

  const openReplay = async (recId: string) => {
    setReplayLoading(true);
    try {
      const { text } = await fetchReplay(nodeId, recId);
      setReplay({ id: recId, ...parseCast(text) });
    } catch (e) {
      message.error(`回放数据获取失败：${(e as Error).message}`);
    } finally {
      setReplayLoading(false);
    }
  };

  const verify = async (recId: string) => {
    try {
      const r = await verifyRecording(nodeId, recId);
      setVerified((v) => ({ ...v, [recId]: r }));
      if (r.ok) message.success("录像完整性校验通过");
      else message.warning(`完整性校验未通过：${r.reason}`);
    } catch (e) {
      message.error(`校验失败：${(e as Error).message}`);
    }
  };

  useEffect(() => () => wsRef.current?.close(), []);

  const connect = () => {
    if (!nodeId) { message.warning("暂无节点，请先在被控端启动 agent 接入"); return; }
    wsRef.current?.close();
    setLines([]);
    const ws = new WebSocket(wsUrl(nodeId, "terminal"));
    wsRef.current = ws;
    ws.onopen = () => { setConnected(true); setLines((l) => [...l, `-- connected ${nodeId} --`]); };
    ws.onclose = () => setConnected(false);
    ws.onerror = () => setLines((l) => [...l, "-- websocket error（节点离线或通道不可用）--"]);
    ws.onmessage = (ev) => setLines((l) => [...l.slice(-500), ev.data]);
  };

  const send = () => {
    if (!input.trim()) return;
    wsRef.current?.send(input + "\n");
    setInput("");
  };

  useEffect(() => {
    const box = boxRef.current;
    if (box) box.scrollTop = box.scrollHeight; // jsdom lacks scrollTo
  }, [lines]);

  return (
    <div>
      <Typography.Title level={4}>终端</Typography.Title>
      <Space style={{ marginBottom: 8 }}>
        <Select value={nodeId} onChange={setNodeId} style={{ width: 200 }}
          placeholder="暂无节点，请先接入被控端"
          options={nodes.map((n) => ({ value: n.nodeId, label: `${n.hostname} (${n.nodeId})` }))} />
        <Button type="primary" onClick={connect}>{connected ? "重连" : "连接节点"}</Button>
      </Space>
      <div ref={boxRef} style={{ background: "var(--taoops-term-bg, #000)", color: "var(--taoops-term-fg, #0f0)", fontFamily: "monospace", fontSize: 13, height: 420, overflow: "auto", padding: 8, borderRadius: 4, whiteSpace: "pre-wrap" }}>
        {lines.join("\n")}
      </div>
      <Space.Compact style={{ width: "100%", marginTop: 8 }}>
        <Input
          value={input}
          onChange={(e: React.ChangeEvent<HTMLInputElement>) => setInput(e.target.value)}
          onPressEnter={send}
          placeholder={connected ? "输入命令回车发送" : "先连接节点"}
          disabled={!connected}
        />
        <Button onClick={send} disabled={!connected}>发送</Button>
      </Space.Compact>

      <Typography.Title level={5} style={{ marginTop: 24 }}>会话录像（FR-B7-1）</Typography.Title>
      <Space style={{ marginBottom: 8 }}>
        <Button icon={<ReloadOutlined />} onClick={loadRecordings} loading={recLoading}>加载录像列表</Button>
      </Space>
      <Table<RecEntry> sticky scroll={{ y: "calc(100vh - 320px)" }}
        rowKey="id"
        size="small"
        loading={recLoading}
        dataSource={recs}
        pagination={{ pageSize: 5 }}
        columns={[
          { title: "会话", dataIndex: "session", width: 110 },
          {
            title: "开始时间",
            dataIndex: "created_ms",
            width: 170,
            render: (ms: number) => new Date(ms).toLocaleString(),
          },
          { title: "事件数", dataIndex: "events", width: 80 },
          { title: "大小(B)", dataIndex: "bytes", width: 90 },
          {
            title: "SHA-256",
            dataIndex: "sha256",
            width: 140,
            render: (sha: string | undefined) => (sha ? `${sha.slice(0, 12)}…` : "未定稿"),
          },
          {
            title: "完整性",
            key: "integrity",
            width: 120,
            render: (_: unknown, r: RecEntry) => {
              const v = verified[r.id];
              if (!v) return <Tag>未校验</Tag>;
              return v.ok ? <Tag color="green">通过</Tag> : <Tag color="red">破坏</Tag>;
            },
          },
          {
            title: "操作",
            key: "ops",
            width: 160,
            render: (_: unknown, r: RecEntry) => (
              <Space>
                <Button size="small" icon={<PlayCircleOutlined />} loading={replayLoading && replay?.id === r.id}
                  onClick={() => openReplay(r.id)}>回放</Button>
                <Button size="small" icon={<SafetyCertificateOutlined />} onClick={() => verify(r.id)}>校验</Button>
              </Space>
            ),
          },
        ]}
      />
      {replay && (
        <div style={{ marginTop: 12 }}>
          <Typography.Text type="secondary">
            回放 {replay.id}
            {replay.error ? `（解析异常：${replay.error}）` : `（${replay.events.length} 个输出块，按时间轴渲染）`}
          </Typography.Text>
          <div data-testid="term-replay" style={{ background: "var(--taoops-term-bg, #111)", color: "var(--taoops-term-fg, #ddd)", fontFamily: "monospace", fontSize: 12, maxHeight: 300, overflow: "auto", padding: 8, borderRadius: 4, whiteSpace: "pre-wrap" }}>
            {replay.events.map((ev, i) => (
              <div key={i} style={{ borderBottom: "1px solid #222", padding: "2px 0" }}>
                <span style={{ color: "#6f9", marginRight: 8 }}>+{ev.time.toFixed(3)}s</span>
                {ev.event_data}
              </div>
            ))}
          </div>
        </div>
      )}

      <Typography.Title level={5} style={{ marginTop: 24 }}>端口转发（FR-B7-3）</Typography.Title>
      <Space style={{ marginBottom: 8 }} wrap>
        <Input placeholder="规则名称" value={pfName} onChange={(e) => setPfName(e.target.value)} style={{ width: 140 }} />
        <Select value={pfMode} onChange={setPfMode} style={{ width: 110 }}
          options={[{ value: "local", label: "本地转发" }, { value: "remote", label: "远程转发" }]} />
        <Input placeholder="监听 0.0.0.0:8080" value={pfListen} onChange={(e) => setPfListen(e.target.value)} style={{ width: 200 }} />
        <Input placeholder="目标 127.0.0.1:3306" value={pfTarget} onChange={(e) => setPfTarget(e.target.value)} style={{ width: 200 }} />
        <Button icon={<ApiOutlined />} onClick={addPfRule} loading={pfBusy}>添加规则</Button>
        <Button icon={<ReloadOutlined />} onClick={loadPfRules} loading={pfLoading}>刷新状态</Button>
      </Space>
      <Table<PfStatus> sticky scroll={{ y: "calc(100vh - 320px)" }}
        rowKey="id"
        size="small"
        loading={pfLoading}
        dataSource={pfRules}
        pagination={{ pageSize: 5 }}
        columns={[
          { title: "名称", dataIndex: "name", width: 130 },
          { title: "模式", dataIndex: "mode", width: 80, render: (m: string) => (m === "local" ? "本地" : "远程") },
          { title: "监听", dataIndex: "listen_addr", width: 170 },
          { title: "目标", dataIndex: "target_addr", width: 170 },
          {
            title: "运行",
            key: "running",
            width: 90,
            render: (_: unknown, r: PfStatus) =>
              r.running ? <Tag color="green">运行中</Tag> : <Tag>未运行</Tag>,
          },
          {
            title: "异常",
            dataIndex: "last_err",
            width: 140,
            render: (err: string | undefined) => (err ? <Typography.Text type="danger">{err}</Typography.Text> : "-"),
          },
          {
            title: "操作",
            key: "ops",
            width: 150,
            render: (_: unknown, r: PfStatus) => (
              <Space>
                <Switch size="small" checked={r.enabled} onChange={(v) => togglePfRule(r.id, v)} />
                <Button size="small" danger icon={<DeleteOutlined />} onClick={() => removePfRule(r.id)}>删除</Button>
              </Space>
            ),
          },
        ]}
      />

      <Typography.Title level={5} style={{ marginTop: 24 }}>命令库（FR-B7-4）</Typography.Title>
      <Space style={{ marginBottom: 8 }} wrap>
        <Input placeholder="片段名称" value={snipName} onChange={(e) => setSnipName(e.target.value)} style={{ width: 140 }} />
        <Input placeholder="命令，如 systemctl status nginx" value={snipCommand} onChange={(e) => setSnipCommand(e.target.value)} style={{ width: 280 }} />
        <Input placeholder="备注（可选）" value={snipDesc} onChange={(e) => setSnipDesc(e.target.value)} style={{ width: 160 }} />
        <Input placeholder="标签（可选，逗号分隔）" value={snipTags} onChange={(e) => setSnipTags(e.target.value)} style={{ width: 160 }} />
        <Button type="primary" icon={<BookOutlined />} onClick={saveSnip} loading={snipBusy}>
          {snipEditing ? "保存修改" : "添加片段"}
        </Button>
        {snipEditing && <Button onClick={() => { setSnipEditing(null); setSnipName(""); setSnipCommand(""); setSnipDesc(""); setSnipTags(""); }}>取消编辑</Button>}
        <Button icon={<ReloadOutlined />} onClick={loadSnips} loading={snipLoading}>刷新列表</Button>
      </Space>
      <Table<SnippetEntry> sticky scroll={{ y: "calc(100vh - 320px)" }}
        rowKey="id"
        size="small"
        loading={snipLoading}
        dataSource={snips}
        pagination={{ pageSize: 5 }}
        columns={[
          { title: "名称", dataIndex: "name", width: 130 },
          { title: "命令", dataIndex: "command", ellipsis: true },
          { title: "备注", dataIndex: "description", ellipsis: true, width: 160 },
          { title: "标签", dataIndex: "tags", width: 120, render: (t: string | undefined) => (t ? t : "-") },
          {
            title: "操作",
            key: "ops",
            width: 200,
            render: (_: unknown, s: SnippetEntry) => (
              <Space>
                <Button size="small" icon={<ThunderboltOutlined />} loading={runBusy && runOutput?.id === s.id}
                  onClick={() => runSnip(s)}>运行</Button>
                <Button size="small" onClick={() => editSnip(s)}>编辑</Button>
                <Button size="small" danger icon={<DeleteOutlined />} onClick={() => removeSnip(s.id)}>删除</Button>
              </Space>
            ),
          },
        ]}
      />
      {runOutput && (
        <div style={{ marginTop: 12 }}>
          <Typography.Text type="secondary">运行结果（退出码 {runOutput.code}）</Typography.Text>
          <pre data-testid="snip-run-output" style={{ background: "var(--taoops-term-bg, #000)", color: "var(--taoops-term-fg, #0f0)", padding: 8, borderRadius: 4, maxHeight: 240, overflow: "auto", fontSize: 12, whiteSpace: "pre-wrap", margin: 0 }}>
            {runOutput.text}
          </pre>
        </div>
      )}
    </div>
  );
}
