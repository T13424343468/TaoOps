import { useCallback, useEffect, useRef, useState } from "react";
import { Button, Input, Select, Space, Table, Tag, Typography, message } from "antd";
import { PlayCircleOutlined, SafetyCertificateOutlined, ReloadOutlined } from "@ant-design/icons";
import { api, wsUrl } from "../api/client";
import { mockNodes } from "../api/mock";

// Real WebSocket terminal: /ws/agent/{nodeId}/terminal (protocol contract §1).
// FR-B7-1 会话录像审计：录像列表 / 分页回放（asciicast v2 按时间轴渲染）/
// 完整性校验，走 /api/nodes/{id}/term/recordings*（回放只读，GET 口径）。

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
  const [nodeId, setNodeId] = useState(mockNodes()[0]?.nodeId ?? "node-01");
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
          options={mockNodes().map((n) => ({ value: n.nodeId, label: `${n.hostname} (${n.nodeId})` }))} />
        <Button type="primary" onClick={connect}>{connected ? "重连" : "连接节点"}</Button>
      </Space>
      <div ref={boxRef} style={{ background: "#000", color: "#0f0", fontFamily: "monospace", fontSize: 13, height: 420, overflow: "auto", padding: 8, borderRadius: 4, whiteSpace: "pre-wrap" }}>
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
      <Table<RecEntry>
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
          <div data-testid="term-replay" style={{ background: "#111", color: "#ddd", fontFamily: "monospace", fontSize: 12, maxHeight: 300, overflow: "auto", padding: 8, borderRadius: 4, whiteSpace: "pre-wrap" }}>
            {replay.events.map((ev, i) => (
              <div key={i} style={{ borderBottom: "1px solid #222", padding: "2px 0" }}>
                <span style={{ color: "#6f9", marginRight: 8 }}>+{ev.time.toFixed(3)}s</span>
                {ev.event_data}
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
