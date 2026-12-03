import { useCallback, useEffect, useState } from "react";
import { Button, Card, Col, ColorPicker, Form, Modal, Row, Statistic, Switch, Table, Tag, Typography, message } from "antd";
import { api } from "../api/client";
import { saveServerTheme, useTheme, type ThemeSettings } from "../theme";

// FR-A22：节点健康表真连 /api/nodes，展示连接状态与最近在线时间；
// 断连告警由面板后台巡检（NodeOfflineMonitor），此处仅展示。
// FR-A23：24h 峰值 CPU 真连 /api/nodes/{id}/metrics（中控内存环形缓冲）。
interface NodeView {
  nodeId: string;
  hostname: string;
  lastSeenMs: number;
  registeredAtMs: number;
  commandConnected: boolean;
}

interface MetricPoint {
  ts: number;
  cpu_used_pct: number;
}

// backlog C2：K8s 集群健康总览。
interface ClusterHealth {
  cluster: string;
  version: string;
  nodes_total: number;
  nodes_notready: number;
  pods_total: number;
  unhealthy_pods: string[];
  error: string | null;
}

const fmtTime = (ms: number) => (ms > 0 ? new Date(ms).toLocaleString() : "—");

export default function DashPage() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [peakCpu, setPeakCpu] = useState<number | null>(null);
  const [k8sHealth, setK8sHealth] = useState<ClusterHealth[]>([]);

  const loadNodes = useCallback(async () => {
    try { setNodes(await api<NodeView[]>("/api/nodes")); }
    catch { setNodes([]); }
  }, []);

  // 24h 峰值 CPU：汇总所有节点环形缓冲内的采样点取最大值。
  const loadPeak = useCallback(async (list: NodeView[]) => {
    try {
      const all = await Promise.all(
        list.map((n) => api<MetricPoint[]>(`/api/nodes/${encodeURIComponent(n.nodeId)}/metrics?hours=24`).catch(() => [] as MetricPoint[])),
      );
      // 采样点可能缺 cpu_used_pct 字段（旧版本被控端），过滤非有限值防 NaN 渲染。
      const peaks = all.flat().map((p) => p?.cpu_used_pct).filter((v): v is number => typeof v === "number" && Number.isFinite(v));
      setPeakCpu(peaks.length > 0 ? Math.max(...peaks) : null);
    } catch { setPeakCpu(null); }
  }, []);

  useEffect(() => { void loadNodes(); }, [loadNodes]);
  useEffect(() => { void loadPeak(nodes); }, [nodes, loadPeak]);
  // 缺陷①修复（老板令 2026-12-03）：keep-alive 页签切回总览时重拉节点，消除陈旧渲染
  // （页签壳 display 切换不卸载组件，仅靠挂载加载会在切回时显示旧数据）。
  useEffect(() => {
    const onActivate = (e: Event) => {
      if ((e as CustomEvent<string>).detail === "/dash") void loadNodes(); // /dash = registry HOME_PATH
    };
    window.addEventListener("taoops_tab_activated", onActivate);
    return () => window.removeEventListener("taoops_tab_activated", onActivate);
  }, [loadNodes]);
  // K8s 集群健康：无集群时静默为空，不报错（面板可能只管单机）。
  useEffect(() => {
    api<ClusterHealth[]>("/api/k8s/health").then(setK8sHealth).catch(() => setK8sHealth([]));
  }, []);

  const online = nodes.filter((n) => n.commandConnected).length;

  return (
    <div>
      <Typography.Title level={4}>
        总览
        <ThemeSettingsEntry />
      </Typography.Title>
      <Row gutter={16}>
        <Col span={6}><Card><Statistic title="节点总数" value={nodes.length} /></Card></Col>
        <Col span={6}><Card><Statistic title="在线" value={online} valueStyle={{ color: "var(--taoops-good, #3E7D5B)" }} /></Card></Col>
        <Col span={6}><Card><Statistic title="离线" value={nodes.length - online} valueStyle={{ color: "var(--taoops-warn, #B96A4B)" }} /></Card></Col>
        <Col span={6}><Card><Statistic title="24h 峰值 CPU%" value={peakCpu === null ? "—" : peakCpu.toFixed(1)} /></Card></Col>
      </Row>
      <Card title="节点健康" style={{ marginTop: 16 }} size="small">
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey="nodeId"
          size="small"
          pagination={false}
          dataSource={nodes}
          locale={{ emptyText: "暂无节点" }}
          columns={[
            { title: "节点", dataIndex: "hostname" },
            { title: "ID", dataIndex: "nodeId", render: (v: string) => v.slice(0, 8) },
            {
              title: "连接状态", dataIndex: "commandConnected",
              render: (ok: boolean) => ok ? <Tag color="green">在线</Tag> : <Tag color="red">离线</Tag>,
            },
            { title: "最近在线", dataIndex: "lastSeenMs", render: fmtTime },
            { title: "注册时间", dataIndex: "registeredAtMs", render: fmtTime },
          ]}
        />
      </Card>
      {k8sHealth.length > 0 && (
        <Card title="K8s 集群健康" style={{ marginTop: 16 }} size="small">
          <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
            rowKey="cluster"
            size="small"
            pagination={false}
            dataSource={k8sHealth}
            locale={{ emptyText: "暂无数据" }}
            columns={[
              { title: "集群", dataIndex: "cluster" },
              { title: "版本", dataIndex: "version" },
              { title: "节点", render: (_, c: ClusterHealth) => (
                <span>{c.nodes_total - c.nodes_notready}/{c.nodes_total}
                  {c.nodes_notready > 0 && <Tag color="red" style={{ marginLeft: 8 }}>NotReady {c.nodes_notready}</Tag>}
                </span>
              ) },
              { title: "Pod 数", dataIndex: "pods_total" },
              {
                title: "异常 Pod", dataIndex: "unhealthy_pods",
                render: (list: string[], c: ClusterHealth) => c.error
                  ? <Tag color="orange">巡检失败：{c.error}</Tag>
                  : list.length === 0 ? <Tag color="green">正常</Tag>
                    : <span>{list.slice(0, 3).join("、")}{list.length > 3 && ` 等 ${list.length} 个`}</span>,
              },
            ]}
          />
        </Card>
      )}
    </div>
  );
}

// 主题设置入口（FR-B10-3）：dash 页弹窗，主题色 + 暗色模式，PUT /api/themes 落盘。
function ThemeSettingsEntry() {
  const { theme, setTheme } = useTheme();
  const [open, setOpen] = useState(false);
  const [color, setColor] = useState<string>(theme.theme_color);
  const [dark, setDark] = useState<boolean>(theme.dark_mode);
  const [busy, setBusy] = useState(false);

  const openModal = () => {
    setColor(theme.theme_color);
    setDark(theme.dark_mode);
    setOpen(true);
  };

  const save = async () => {
    setBusy(true);
    try {
      const next: ThemeSettings = { theme_color: color, dark_mode: dark };
      const saved = await saveServerTheme(next);
      setTheme(saved); // 即时套用（ConfigProvider 重渲染）
      message.success("主题已保存并生效");
      setOpen(false);
    } catch (e) {
      message.error(e instanceof Error ? e.message : "保存失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Button type="link" size="small" style={{ marginLeft: 12 }} onClick={openModal}>主题设置</Button>
      <Modal
        title="主题设置"
        open={open}
        onOk={save}
        confirmLoading={busy}
        onCancel={() => setOpen(false)}
        okText="保存"
        destroyOnHidden
      >
        <Form layout="vertical">
          <Form.Item label="主题色">
            <ColorPicker value={color} onChange={(c) => setColor(c.toHexString())} showText />
          </Form.Item>
          <Form.Item label="暗色模式">
            <Switch checked={dark} onChange={setDark} />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
