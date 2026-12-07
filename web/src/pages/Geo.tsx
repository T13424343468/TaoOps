import { useCallback, useEffect, useState } from "react";
import { Button, Card, Form, Input, Select, Space, Table, Tag, Typography, message } from "antd";
import { api } from "../api/client";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

// GEO 地区限制页（FR-B5-5）：真连 POST /api/nodes/{id}/geoip。
// rules/match_test/report 只读（ReadOnly+），reload/set_rules 限 Operator+（后端 GeoIpPolicy 分级）。
// 内置表钉住内网/保留段；用户规则（rules.json）最长前缀匹配；离线无云端依赖。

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

interface GeoRule {
  name: string;
  action: string; // allow | deny
  cidrs: string[];
}

interface RulesView {
  default_action: string;
  regions: GeoRule[];
}

interface MatchResult {
  ip: string;
  region: string;
  action: string;
  source: string; // builtin | rule | default | error
  cidr?: string;
}

interface RegionCount {
  region: string;
  action: string;
  count: number;
}

async function geoOp(nodeId: string, req: Record<string, unknown>): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/geoip`, {
    method: "POST",
    body: JSON.stringify({ timeoutMs: 60000, ...req }),
  });
}

function parseRules(output: string): { rules: RulesView | null; loadError: string } {
  try {
    const parsed = JSON.parse(output);
    if (parsed?.status) {
      const st = typeof parsed.status === "string" ? JSON.parse(parsed.status) : parsed.status;
      return { rules: st?.rules ?? st ?? null, loadError: st?.load_error ?? "" };
    }
    return { rules: null, loadError: "" };
  } catch {
    return { rules: null, loadError: "" };
  }
}

function parseMatches(output: string): MatchResult[] {
  try {
    const parsed = JSON.parse(output);
    const arr = parsed?.results ?? parsed;
    return Array.isArray(arr) ? arr : [];
  } catch {
    return [];
  }
}

function parseReport(output: string): RegionCount[] {
  try {
    const parsed = JSON.parse(output);
    const arr = parsed?.by_region ?? parsed;
    return Array.isArray(arr) ? arr : [];
  } catch {
    return [];
  }
}

const sourceTag: Record<string, React.ReactNode> = {
  builtin: <Tag color="purple">内置表</Tag>,
  rule: <Tag color="blue">自定义规则</Tag>,
  default: <Tag>默认动作</Tag>,
  error: <Tag color="red">解析失败</Tag>,
};

const actionTag: Record<string, React.ReactNode> = {
  allow: <Tag color="green">放行</Tag>,
  deny: <Tag color="red">封禁</Tag>,
};

export default function Geo() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [nodeId, setNodeId] = useState<string>("");
  const [rules, setRules] = useState<RulesView | null>(null);
  const [loadError, setLoadError] = useState<string>("");
  const [matches, setMatches] = useState<MatchResult[]>([]);
  const [report, setReport] = useState<RegionCount[]>([]);
  const [loading, setLoading] = useState(false);
  const [testForm] = Form.useForm();
  const [rulesForm] = Form.useForm();
  const [msg, contextHolder] = message.useMessage();

  const loadNodes = useCallback(async () => {
    const list = await api<NodeView[]>("/api/nodes");
    setNodes(list);
    setNodeId((cur) => cur || list.find((n) => n.commandConnected)?.nodeId || list[0]?.nodeId || "");
  }, []);
  useEffect(() => { void loadNodes(); }, [loadNodes]);

  const refresh = useCallback(async () => {
    if (!nodeId) return;
    setLoading(true);
    try {
      const res = await geoOp(nodeId, { op: "rules" });
      const { rules: r, loadError: le } = parseRules(res.output);
      setRules(r);
      setLoadError(le);
    } catch (e) {
      msg.error(`加载失败：${(e as Error).message}`);
    } finally {
      setLoading(false);
    }
  }, [nodeId, msg]);

  useEffect(() => { void refresh(); }, [refresh]);

  const refreshGeo = useCallback(() => { void loadNodes(); void refresh(); }, [loadNodes, refresh]);
  useRefreshOnTabActivate("/geo", refreshGeo);

  const onMatchTest = async () => {
    const v = await testForm.validateFields();
    try {
      const res = await geoOp(nodeId, { op: "match_test", ips: v.ips });
      if (res.exit_code !== 0) throw new Error(res.output || `exit ${res.exit_code}`);
      setMatches(parseMatches(res.output));
      msg.success("匹配完成");
    } catch (e) {
      msg.error(`匹配失败：${(e as Error).message}`);
    }
  };

  const onReport = async () => {
    const v = await testForm.validateFields();
    try {
      const res = await geoOp(nodeId, { op: "report", ips: v.ips });
      if (res.exit_code !== 0) throw new Error(res.output || `exit ${res.exit_code}`);
      setReport(parseReport(res.output));
      msg.success("报表已生成");
    } catch (e) {
      msg.error(`报表失败：${(e as Error).message}`);
    }
  };

  const onSaveRules = async () => {
    const v = await rulesForm.validateFields();
    let regions: GeoRule[];
    try {
      regions = JSON.parse(v.rulesJson);
    } catch {
      msg.error("规则 JSON 格式不正确");
      return;
    }
    try {
      const payload = JSON.stringify({ default_action: v.defaultAction, regions });
      const res = await geoOp(nodeId, { op: "set_rules", rules: payload });
      if (res.exit_code !== 0) throw new Error(res.output || `exit ${res.exit_code}`);
      msg.success("规则已保存并热加载");
      await refresh();
    } catch (e) {
      msg.error(`保存失败：${(e as Error).message}`);
    }
  };

  const onReload = async () => {
    try {
      const res = await geoOp(nodeId, { op: "reload" });
      if (res.exit_code !== 0) throw new Error(res.output || `exit ${res.exit_code}`);
      msg.success("规则已热重载");
      await refresh();
    } catch (e) {
      msg.error(`重载失败：${(e as Error).message}`);
    }
  };

  return (
    <div>
      {contextHolder}
      <Typography.Title level={4}>GEO 地区限制（离线 IP 库）</Typography.Title>
      <Space style={{ marginBottom: 12 }}>
        <Select
          style={{ minWidth: 240 }}
          value={nodeId || undefined}
          onChange={(v: string) => setNodeId(v)}
          options={nodes.map((n) => ({
            value: n.nodeId,
            label: `${n.hostname || n.nodeId}${n.commandConnected ? "" : "（离线）"}`,
          }))}
          placeholder="选择节点"
        />
        <Button onClick={() => void refresh()} loading={loading}>刷新</Button>
        <Button onClick={() => void onReload()}>热重载规则</Button>
      </Space>

      {loadError ? (
        <Card size="small" style={{ marginBottom: 16, borderColor: "var(--taoops-warn, #B96A4B)", background: "var(--taoops-warn-bg, #FBF1EC)" }}>
          <Typography.Text type="warning">规则文件读取异常（当前按内置表分类）：{loadError}</Typography.Text>
        </Card>
      ) : null}

      <Card size="small" title="当前规则（内置表 + 自定义地区）" style={{ marginBottom: 16 }}>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          rowKey={(r: GeoRule) => r.name}
          size="small"
          pagination={false}
          loading={loading}
          dataSource={rules?.regions ?? []}
          columns={[
            { title: "地区名", dataIndex: "name" },
            { title: "动作", dataIndex: "action", render: (a: string) => actionTag[a] ?? a },
            { title: "CIDR 列表", dataIndex: "cidrs", render: (c: string[]) => (c?.length ? c.join("，") : "—") },
          ]}
          locale={{ emptyText: loading ? "加载中…" : "暂无自定义地区规则（未匹配 IP 走默认动作）" }}
        />
        {rules ? (
          <Typography.Text type="secondary" style={{ display: "block", marginTop: 8 }}>
            未命中任何规则的公网 IP 默认动作：{actionTag[rules.default_action] ?? rules.default_action}
          </Typography.Text>
        ) : null}
      </Card>

      <Card size="small" title="匹配测试与来源报表" style={{ marginBottom: 16 }}>
        <Form form={testForm} layout="vertical" initialValues={{ ips: "" }}>
          <Form.Item name="ips" label="IP 列表（逗号分隔，如 8.8.8.8,192.168.1.10）"
            rules={[{ required: true, message: "请输入至少一个 IP" }]}>
            <Input placeholder="8.8.8.8,192.168.1.10" />
          </Form.Item>
          <Space>
            <Button type="primary" onClick={() => void onMatchTest()}>逐个匹配</Button>
            <Button onClick={() => void onReport()}>按地区聚合报表</Button>
          </Space>
        </Form>
      </Card>

      {matches.length > 0 ? (
        <Card size="small" title="匹配结果" style={{ marginBottom: 16 }}>
          <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
            rowKey={(r: MatchResult) => `${r.ip}-${r.source}`}
            size="small"
            pagination={false}
            dataSource={matches}
            columns={[
              { title: "IP", dataIndex: "ip" },
              { title: "地区", dataIndex: "region" },
              { title: "动作", dataIndex: "action", render: (a: string) => actionTag[a] ?? a },
              { title: "来源", dataIndex: "source", render: (s: string) => sourceTag[s] ?? s },
              { title: "命中网段", dataIndex: "cidr", render: (c: string) => c ?? "—" },
            ]}
          />
        </Card>
      ) : null}

      {report.length > 0 ? (
        <Card size="small" title="攻击来源地区聚合（按次数降序）" style={{ marginBottom: 16 }}>
          <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
            rowKey={(r: RegionCount) => r.region}
            size="small"
            pagination={false}
            dataSource={report}
            columns={[
              { title: "地区", dataIndex: "region" },
              { title: "动作", dataIndex: "action", render: (a: string) => actionTag[a] ?? a },
              { title: "次数", dataIndex: "count" },
            ]}
          />
        </Card>
      ) : null}

      <Card size="small" title="保存自定义地区规则（Operator+）">
        <Form form={rulesForm} layout="vertical" initialValues={{ defaultAction: "allow" }}>
          <Form.Item name="defaultAction" label="默认动作（未命中规则的公网 IP）" rules={[{ required: true }]}>
            <Select style={{ width: 160 }} options={[
              { value: "allow", label: "放行" },
              { value: "deny", label: "封禁" },
            ]} />
          </Form.Item>
          <Form.Item name="rulesJson" label='地区规则 JSON（如 [{"name":"海外","action":"deny","cidrs":["1.0.0.0/8"]}]）'
            rules={[{ required: true, message: "请粘贴规则 JSON" }]}>
            <Input.TextArea rows={5} placeholder='[{"name":"海外","action":"deny","cidrs":["1.0.0.0/8"]}]' />
          </Form.Item>
          <Button type="primary" onClick={() => void onSaveRules()}>保存并热加载</Button>
        </Form>
      </Card>
    </div>
  );
}
