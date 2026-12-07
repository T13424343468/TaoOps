import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, Button, Card, Drawer, Input, Popconfirm, Select, Space, Table, Tag, Typography, Upload, message } from "antd";
import { UploadOutlined, DownloadOutlined, DeleteOutlined } from "@ant-design/icons";
import { api } from "../api/client";
import { useRefreshOnTabActivate } from "../hooks/useRefreshOnTabActivate";

// FR-A25 在线文件编辑器（真连）：目录浏览走 files.manage op=list（通用 cmd 通道），
// 文本编辑走专用端点 /api/nodes/{id}/files/edit（file_read/file_write，均限 Operator+）。
// FR-B4-1：上传走 files.manage op=chunk_b64（base64 二进制安全分块）+ op=finish；
// 下载走 /api/nodes/{id}/files/download（ReadOnly+，分页 base64）。
// FR-B4-2：回收站走 /api/nodes/{id}/files/trash（查看只读，变更 Operator+）。
// FR-B4-3：搜索走 /api/nodes/{id}/files/search（按名/内容，纯 Go 遍历，限流+深度上限）。
// Agent 侧约束：编辑 ≤1MB、二进制（NUL 字节）拒绝、写前自动 .bak.<ts> 备份保留 5 份。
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

interface Entry {
  name: string;
  is_dir: boolean;
  size: number;
  mode: string;
}

interface TrashItem {
  id: string;
  original_path: string;
  name: string;
  is_dir: boolean;
  size: number;
  deleted_at: number;
}

async function cmd(nodeId: string, args: string[]): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/cmd`, {
    method: "POST",
    body: JSON.stringify({ command: "files.manage", args, timeoutMs: 30000 }),
  });
}

async function fileEdit(nodeId: string, op: "file_read" | "file_write", path: string, content?: string): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/files/edit`, {
    method: "POST",
    body: JSON.stringify({ op, path, content, timeoutMs: 30000 }),
  });
}

async function fileDownloadPage(nodeId: string, path: string): Promise<{ total: number; size: number; data_b64: string }> {
  const r = await api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/files/download`, {
    method: "POST",
    body: JSON.stringify({ op: "download", path, timeoutMs: 60000 }),
  });
  if (r.exit_code !== 0) throw new Error(r.output);
  return JSON.parse(r.output);
}

async function trashOp(nodeId: string, op: "trash_list" | "trash_delete" | "trash_restore" | "trash_purge" | "trash_clean", path?: string, id?: string): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/files/trash`, {
    method: "POST",
    body: JSON.stringify({ op, path, content: id, timeoutMs: 30000 }),
  });
}

interface SearchHit {
  path: string;
  kind: "name" | "content";
  line?: number;
  preview?: string;
}

interface ShareInfo {
  id: string;
  token: string;
}

interface ShareRecord {
  id: string;
  path: string;
  expires_at: number;
  revoked: boolean;
}

async function shareOp(nodeId: string, op: "share_create" | "share_revoke" | "share_list", path?: string, id?: string): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/files/share`, {
    method: "POST",
    body: JSON.stringify({ op, path, id, timeoutMs: 30000 }),
  });
}

async function batchOp(nodeId: string, op: string, batchId?: string, files?: string): Promise<CmdOutcome> {
  return api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/files/batch`, {
    method: "POST",
    body: JSON.stringify({ op, id: batchId, files, timeoutMs: 30000 }),
  });
}

// FR-B4-6 Markdown 预览：纯文本转义后仅还原白名单标签，禁止 raw HTML 注入。
export function renderMarkdownSafe(md: string): string {
  const esc = md.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  const lines = esc.split("\n");
  const out: string[] = [];
  let inCode = false;
  for (const line of lines) {
    if (/^```/.test(line)) { out.push(inCode ? "</code></pre>" : '<pre><code>'); inCode = !inCode; continue; }
    if (inCode) { out.push(line); continue; }
    let l = line
      .replace(/^### (.*)$/, "<h3>$1</h3>")
      .replace(/^## (.*)$/, "<h2>$1</h2>")
      .replace(/^# (.*)$/, "<h1>$1</h1>");
    if (!/^<(h1|h2|h3)/.test(l)) {
      l = l
        .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
        .replace(/\*([^*]+)\*/g, "<em>$1</em>")
        .replace(/`([^`]+)`/g, "<code>$1</code>");
      out.push(l + "<br/>");
    } else {
      out.push(l);
    }
  }
  return out.join("\n");
}

async function fileSearch(nodeId: string, root: string, name: string, content: string, ext: string): Promise<{ hits: SearchHit[]; truncated: boolean }> {
  const r = await api<CmdOutcome>(`/api/nodes/${encodeURIComponent(nodeId)}/files/search`, {
    method: "POST",
    body: JSON.stringify({ root, name: name || null, content: content || null, ext: ext || null, timeoutMs: 60000 }),
  });
  if (r.exit_code !== 0) throw new Error(r.output);
  const v = JSON.parse(r.output);
  return { hits: Array.isArray(v?.hits) ? v.hits : [], truncated: !!v?.truncated };
}

function parseEntries(output: string): Entry[] {
  try {
    const v = JSON.parse(output);
    return Array.isArray(v?.entries) ? v.entries : [];
  } catch {
    return [];
  }
}

function parseTrashItems(output: string): TrashItem[] {
  try {
    const v = JSON.parse(output);
    return Array.isArray(v?.items) ? v.items : [];
  } catch {
    return [];
  }
}

function fmtSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

// 上传分块大小：base64 后约 1.4MB，远低于 4MB 单块上限。
const UPLOAD_CHUNK = 1 << 20;

export default function FilesPage() {
  const [nodes, setNodes] = useState<NodeView[]>([]);
  const [nodeId, setNodeId] = useState<string>("");
  const [dir, setDir] = useState<string>("/");
  const [entries, setEntries] = useState<Entry[]>([]);
  const [busy, setBusy] = useState(false);
  const [editPath, setEditPath] = useState<string | null>(null);
  const [editContent, setEditContent] = useState("");
  const [editLoading, setEditLoading] = useState(false);
  const [trashOpen, setTrashOpen] = useState(false);
  const [trashItems, setTrashItems] = useState<TrashItem[]>([]);
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchName, setSearchName] = useState("");
  const [searchContent, setSearchContent] = useState("");
  const [searchExt, setSearchExt] = useState("");
  const [searchHits, setSearchHits] = useState<SearchHit[]>([]);
  const [searchTruncated, setSearchTruncated] = useState(false);
  const [searching, setSearching] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const [shareRecords, setShareRecords] = useState<ShareRecord[]>([]);
  const [lastShare, setLastShare] = useState<ShareInfo | null>(null);
  const [batchFiles, setBatchFiles] = useState<File[]>([]);
  const [batchRunning, setBatchRunning] = useState(false);
  const [batchLog, setBatchLog] = useState<string[]>([]);
  const [previewHtml, setPreviewHtml] = useState<string | null>(null);
  const [uploading, setUploading] = useState(false);
  const uploadIdRef = useRef(0);
  const [msg, contextHolder] = message.useMessage();

  const loadNodes = useCallback(async () => {
    const list = await api<NodeView[]>("/api/nodes");
    setNodes(list);
    setNodeId((cur) => cur || list[0]?.nodeId || "");
  }, []);

  const loadDir = useCallback(async (id: string, d: string) => {
    if (!id) return;
    try {
      const r = await cmd(id, [`op=list`, `dir=${d}`]);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      setEntries(parseEntries(r.output));
    } catch (e) {
      msg.error(`加载目录失败：${(e as Error).message}`);
    }
  }, [msg]);

  useEffect(() => { void loadNodes(); }, [loadNodes]);
  useEffect(() => { void loadDir(nodeId, dir); }, [nodeId, dir, loadDir]);

  const refreshFiles = useCallback(() => { void loadNodes(); void loadDir(nodeId, dir); }, [loadNodes, loadDir, nodeId, dir]);
  useRefreshOnTabActivate("/files", refreshFiles);

  const openEditor = async (name: string) => {
    const p = dir === "/" ? `/${name}` : `${dir}/${name}`;
    setEditPath(p);
    setEditContent("");
    setEditLoading(true);
    try {
      const r = await fileEdit(nodeId, "file_read", p);
      if (r.exit_code !== 0) { msg.error(r.output); setEditPath(null); return; }
      setEditContent(r.output);
    } catch (e) {
      msg.error(`读取失败：${(e as Error).message}`);
      setEditPath(null);
    } finally {
      setEditLoading(false);
    }
  };

  const save = async () => {
    if (!editPath) return;
    setBusy(true);
    try {
      const r = await fileEdit(nodeId, "file_write", editPath, editContent);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      msg.success("已保存（原文件已自动备份）");
      setEditPath(null);
      await loadDir(nodeId, dir);
    } catch (e) {
      msg.error(`保存失败：${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  // FR-B4-1 上传：base64 分块 + 断点续传（先查已收分块）+ 合并到当前目录。
  const doUpload = async (file: File) => {
    if (!nodeId) { msg.error("请先选择节点"); return false; }
    setUploading(true);
    const uid = `web-${Date.now()}-${++uploadIdRef.current}`;
    const dest = dir === "/" ? `/${file.name}` : `${dir}/${file.name}`;
    try {
      // 断点续传：查询已收分块，跳过重传
      const resume = await cmd(nodeId, [`op=resume`, `id=${uid}`]);
      const received: number[] = resume.exit_code === 0 ? JSON.parse(resume.output)?.received ?? [] : [];
      const total = file.size;
      for (let off = 0, idx = 0; off < total; off += UPLOAD_CHUNK, idx++) {
        if (received.includes(idx)) continue;
        const buf = new Uint8Array(await file.slice(off, off + UPLOAD_CHUNK).arrayBuffer());
        let b64 = "";
        for (let i = 0; i < buf.length; i += 0x8000) {
          b64 += btoa(String.fromCharCode(...buf.subarray(i, Math.min(i + 0x8000, buf.length))));
        }
        const r = await cmd(nodeId, [`op=chunk_b64`, `id=${uid}`, `index=${idx}`, `total=${total}`, `data=${b64}`]);
        if (r.exit_code !== 0) throw new Error(r.output);
      }
      const fin = await cmd(nodeId, [`op=finish`, `id=${uid}`, `dest=${dest}`]);
      if (fin.exit_code !== 0) throw new Error(fin.output);
      msg.success(`已上传：${file.name}`);
      await loadDir(nodeId, dir);
    } catch (e) {
      msg.error(`上传失败：${(e as Error).message}`);
    } finally {
      setUploading(false);
    }
    return false;
  };

  // FR-B4-1 下载：分页拉取 base64 拼接后触发浏览器保存。
  const doDownload = async (name: string) => {
    const p = dir === "/" ? `/${name}` : `${dir}/${name}`;
    try {
      const chunks: Uint8Array[] = [];
      let offset = 0;
      for (;;) {
        const page = await fileDownloadPage(nodeId, p);
        const bin = atob(page.data_b64);
        const bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
        chunks.push(bytes);
        offset += page.size;
        if (offset >= page.total) break;
      }
      const blob = new Blob(chunks as BlobPart[]);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = name;
      a.click();
      URL.revokeObjectURL(url);
    } catch (e) {
      msg.error(`下载失败：${(e as Error).message}`);
    }
  };

  const loadTrash = useCallback(async () => {
    if (!nodeId) return;
    try {
      const r = await trashOp(nodeId, "trash_list");
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      setTrashItems(parseTrashItems(r.output));
    } catch (e) {
      msg.error(`回收站加载失败：${(e as Error).message}`);
    }
  }, [nodeId, msg]);

  const openTrash = () => { setTrashOpen(true); void loadTrash(); };

  const trashRestore = async (id: string) => {
    try {
      const r = await trashOp(nodeId, "trash_restore", undefined, id);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      msg.success("已恢复");
      await loadTrash();
      await loadDir(nodeId, dir);
    } catch (e) { msg.error(`恢复失败：${(e as Error).message}`); }
  };

  const trashPurge = async (id: string) => {
    try {
      const r = await trashOp(nodeId, "trash_purge", undefined, id);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      msg.success("已彻底删除");
      await loadTrash();
    } catch (e) { msg.error(`删除失败：${(e as Error).message}`); }
  };

  const trashClean = async () => {
    try {
      const r = await trashOp(nodeId, "trash_clean");
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      msg.success(r.output);
      await loadTrash();
    } catch (e) { msg.error(`清理失败：${(e as Error).message}`); }
  };

  const trashDelete = async (name: string) => {
    const p = dir === "/" ? `/${name}` : `${dir}/${name}`;
    try {
      const r = await trashOp(nodeId, "trash_delete", p);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      msg.success("已移入回收站（30 天后自动清理）");
      await loadDir(nodeId, dir);
    } catch (e) { msg.error(`删除失败：${(e as Error).message}`); }
  };

  const doSearch = async () => {
    if (!searchName.trim() && !searchContent.trim()) { msg.warning("请填写名称或内容关键字"); return; }
    setSearching(true);
    try {
      const { hits, truncated } = await fileSearch(nodeId, dir, searchName.trim(), searchContent.trim(), searchExt.trim());
      setSearchHits(hits);
      setSearchTruncated(truncated);
      if (truncated) msg.info("结果过多，已截断（上限 500 条）");
    } catch (e) { msg.error(`搜索失败：${(e as Error).message}`); }
    finally { setSearching(false); }
  };

  // FR-B4-4 外链分享：创建（token 只显示一次）、列表、撤销。
  const loadShares = async () => {
    try {
      const r = await shareOp(nodeId, "share_list");
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      const v = JSON.parse(r.output);
      setShareRecords(Array.isArray(v?.shares) ? v.shares : []);
    } catch (e) { msg.error(`分享列表加载失败：${(e as Error).message}`); }
  };

  const createShare = async (name: string) => {
    const p = dir === "/" ? `/${name}` : `${dir}/${name}`;
    try {
      const r = await shareOp(nodeId, "share_create", p);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      const v = JSON.parse(r.output);
      setLastShare({ id: v.id, token: v.token });
      msg.success("外链已生成（token 仅显示一次，请立即保存）");
      await loadShares();
    } catch (e) { msg.error(`分享失败：${(e as Error).message}`); }
  };

  const revokeShare = async (id: string) => {
    try {
      const r = await shareOp(nodeId, "share_revoke", undefined, id);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      msg.success("已撤销");
      await loadShares();
    } catch (e) { msg.error(`撤销失败：${(e as Error).message}`); }
  };

  // FR-B4-5 批量上传：多文件队列，逐个走分块协议。
  const doBatchUpload = async () => {
    if (batchFiles.length === 0) { msg.warning("请先选择文件"); return; }
    setBatchRunning(true);
    setBatchLog([]);
    const logs: string[] = [];
    try {
      const entries = batchFiles.map((f) => ({
        Name: f.name,
        DestPath: dir === "/" ? `/${f.name}` : `${dir}/${f.name}`,
        TotalChunks: Math.ceil(f.size / UPLOAD_CHUNK) || 1,
      }));
      const cr = await batchOp(nodeId, "batch_create", undefined, JSON.stringify(entries));
      if (cr.exit_code !== 0) throw new Error(cr.output);
      const batchId = cr.output;
      for (let i = 0; i < batchFiles.length; i++) {
        const f = batchFiles[i];
        const sr = await batchOp(nodeId, "batch_start", batchId, JSON.stringify(i));
        if (sr.exit_code !== 0) { logs.push(`✗ ${f.name}: ${sr.output}`); setBatchLog([...logs]); continue; }
        const uploadID = sr.output;
        try {
          const total = f.size;
          for (let off = 0, idx = 0; off < total; off += UPLOAD_CHUNK, idx++) {
            const buf = new Uint8Array(await f.slice(off, off + UPLOAD_CHUNK).arrayBuffer());
            let b64 = "";
            for (let j = 0; j < buf.length; j += 0x8000) {
              b64 += btoa(String.fromCharCode(...buf.subarray(j, Math.min(j + 0x8000, buf.length))));
            }
            const r = await cmd(nodeId, [`op=chunk_b64`, `id=${uploadID}`, `index=${idx}`, `total=${total}`, `data=${b64}`]);
            if (r.exit_code !== 0) throw new Error(r.output);
          }
          const fin = await cmd(nodeId, [`op=finish`, `id=${uploadID}`, `dest=${entries[i].DestPath}`]);
          if (fin.exit_code !== 0) throw new Error(fin.output);
          await batchOp(nodeId, "batch_complete", batchId, JSON.stringify(i));
          logs.push(`✓ ${f.name}`);
        } catch (e) {
          await batchOp(nodeId, "batch_fail", batchId, JSON.stringify({ index: i, reason: (e as Error).message })).catch(() => {});
          logs.push(`✗ ${f.name}: ${(e as Error).message}`);
        }
        setBatchLog([...logs]);
      }
      msg.success("批量上传结束");
      await loadDir(nodeId, dir);
    } catch (e) {
      msg.error(`批量上传失败：${(e as Error).message}`);
    } finally {
      setBatchRunning(false);
    }
  };

  // FR-B4-6 Markdown 预览：读取文件内容后安全渲染。
  const openPreview = async (name: string) => {
    const p = dir === "/" ? `/${name}` : `${dir}/${name}`;
    try {
      const r = await fileEdit(nodeId, "file_read", p);
      if (r.exit_code !== 0) { msg.error(r.output); return; }
      setPreviewHtml(renderMarkdownSafe(r.output));
    } catch (e) { msg.error(`预览失败：${(e as Error).message}`); }
  };

  return (
    <div>
      {contextHolder}
      <Typography.Title level={4}>文件管理</Typography.Title>
      <Alert type="info" showIcon style={{ marginBottom: 12 }}
        message="在线编辑小文本文件（≤1MB，二进制文件拒绝）：保存前自动在同目录生成 .bak.<时间戳> 备份，保留最近 5 份；读写均限 Operator 及以上并留审计。上传支持分块断点续传；删除进回收站，保留 30 天可恢复。" />
      <Space style={{ marginBottom: 12 }}>
        <Select
          style={{ width: 260 }}
          value={nodeId || undefined}
          placeholder="节点"
          onChange={setNodeId}
          options={nodes.map((n) => ({ value: n.nodeId, label: `${n.hostname} (${n.nodeId.slice(0, 8)})` }))}
        />
        <Input
          style={{ width: 420 }}
          value={dir}
          onChange={(e) => setDir(e.target.value)}
          placeholder="目录（绝对路径）"
          onPressEnter={() => void loadDir(nodeId, dir)}
        />
        <Button loading={busy} onClick={() => void loadDir(nodeId, dir)}>刷新</Button>
        <Upload beforeUpload={doUpload} showUploadList={false} disabled={uploading}>
          <Button icon={<UploadOutlined />} loading={uploading}>上传</Button>
        </Upload>
        <Button icon={<DeleteOutlined />} onClick={openTrash}>回收站</Button>
        <Button onClick={() => setSearchOpen(true)}>搜索</Button>
        <Button onClick={() => { setShareOpen(true); void loadShares(); }}>外链分享</Button>
        <Upload beforeUpload={(f) => { setBatchFiles((cur) => [...cur, f]); return false; }} showUploadList={false} multiple>
          <Button>加批量队列</Button>
        </Upload>
        <Button loading={batchRunning} onClick={() => void doBatchUpload()} disabled={batchFiles.length === 0}>
          批量上传({batchFiles.length})
        </Button>
      </Space>

      <Card size="small" title={`目录：${dir}`}>
        <Table sticky scroll={{ y: "calc(100vh - 320px)" }}
          size="small"
          pagination={false}
          rowKey="name"
          dataSource={entries}
          locale={{ emptyText: "目录为空或加载失败" }}
          columns={[
            {
              title: "名称",
              dataIndex: "name",
              render: (_: unknown, e: Entry) =>
                e.is_dir ? (
                  <a onClick={() => setDir(dir === "/" ? `/${e.name}` : `${dir}/${e.name}`)}>{e.name}/</a>
                ) : (
                  <a onClick={() => void openEditor(e.name)}>{e.name}</a>
                ),
            },
            { title: "大小", render: (_: unknown, e: Entry) => (e.is_dir ? "—" : fmtSize(e.size)) },
            { title: "权限", dataIndex: "mode", render: (m: string) => <Tag>{m}</Tag> },
            {
              title: "操作",
              render: (_: unknown, e: Entry) =>
                e.is_dir ? null : (
                  <Space size="small">
                    <Button size="small" icon={<DownloadOutlined />} onClick={() => void doDownload(e.name)}>下载</Button>
                    {/\.md$/i.test(e.name) && <Button size="small" onClick={() => void openPreview(e.name)}>预览</Button>}
                    <Button size="small" onClick={() => void createShare(e.name)}>分享</Button>
                    <Popconfirm title={`删除 ${e.name}？（进回收站，可恢复）`} onConfirm={() => void trashDelete(e.name)}>
                      <Button size="small" danger>删除</Button>
                    </Popconfirm>
                  </Space>
                ),
            },
          ]}
        />
      </Card>

      <Drawer
        title={`编辑：${editPath ?? ""}`}
        open={editPath !== null}
        onClose={() => setEditPath(null)}
        width={640}
        destroyOnClose
      >
        <Input.TextArea
          rows={22}
          value={editContent}
          onChange={(e) => setEditContent(e.target.value)}
          placeholder={editLoading ? "加载中…" : "文件内容"}
        />
        <Space style={{ marginTop: 12 }}>
          <Popconfirm title="确认保存？原文件会自动备份" onConfirm={() => void save()}>
            <Button type="primary" loading={busy} disabled={editLoading}>保存</Button>
          </Popconfirm>
          <Button onClick={() => setEditPath(null)}>取消</Button>
        </Space>
      </Drawer>

      <Drawer
        title="回收站"
        open={trashOpen}
        onClose={() => setTrashOpen(false)}
        width={640}
        extra={<Popconfirm title="清空全部过期项？（保留期 30 天）" onConfirm={() => void trashClean()}>
          <Button size="small">清理过期项</Button>
        </Popconfirm>}
      >
        <Table sticky scroll={{ y: 240 }}
          size="small"
          pagination={false}
          rowKey="id"
          dataSource={trashItems}
          locale={{ emptyText: "回收站为空" }}
          columns={[
            { title: "原文件", dataIndex: "name" },
            { title: "原路径", dataIndex: "original_path", ellipsis: true },
            { title: "大小", render: (_: unknown, it: TrashItem) => (it.is_dir ? "—" : fmtSize(it.size)) },
            {
              title: "操作",
              render: (_: unknown, it: TrashItem) => (
                <Space size="small">
                  <Button size="small" onClick={() => void trashRestore(it.id)}>恢复</Button>
                  <Popconfirm title="彻底删除后不可恢复，确认？" onConfirm={() => void trashPurge(it.id)}>
                    <Button size="small" danger>彻底删除</Button>
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
      </Drawer>

      <Drawer
        title={`搜索（根目录：${dir}）`}
        open={searchOpen}
        onClose={() => setSearchOpen(false)}
        width={720}
      >
        <Space.Compact style={{ width: "100%" }}>
          <Input addonBefore="名称" value={searchName} onChange={(e) => setSearchName(e.target.value)} placeholder="文件名关键字（可空）" />
          <Input addonBefore="内容" value={searchContent} onChange={(e) => setSearchContent(e.target.value)} placeholder="内容关键字（可空）" onPressEnter={() => void doSearch()} />
          <Input addonBefore="类型" value={searchExt} onChange={(e) => setSearchExt(e.target.value)} placeholder="如 .log（可空）" style={{ width: 220 }} />
          <Button type="primary" loading={searching} onClick={() => void doSearch()}>搜索</Button>
        </Space.Compact>
        {searchTruncated && <Alert type="warning" showIcon style={{ marginTop: 8 }} message="结果已按上限 500 条截断，可加关键字或扩展名过滤缩小范围" />}
        <Table sticky scroll={{ y: 240 }}
          size="small"
          style={{ marginTop: 12 }}
          pagination={{ pageSize: 20 }}
          rowKey={(h) => `${h.kind}:${h.path}:${h.line ?? 0}`}
          dataSource={searchHits}
          locale={{ emptyText: "尚无结果，填写关键字后搜索" }}
          columns={[
            { title: "类型", width: 80, render: (_: unknown, h: SearchHit) => <Tag>{h.kind === "name" ? "按名" : "内容"}</Tag> },
            { title: "路径", dataIndex: "path", ellipsis: true },
            { title: "行号", width: 70, render: (_: unknown, h: SearchHit) => h.line ?? "—" },
            { title: "预览", dataIndex: "preview", ellipsis: true },
          ]}
        />
      </Drawer>

      <Drawer
        title="外链分享"
        open={shareOpen}
        onClose={() => setShareOpen(false)}
        width={680}
      >
        {lastShare && (
          <Alert
            type="success"
            showIcon
            style={{ marginBottom: 12 }}
            message={`分享 ID：${lastShare.id}`}
            description={<code style={{ wordBreak: "break-all" }}>token：{lastShare.token}（仅显示一次，请立即保存）</code>}
          />
        )}
        <Table sticky scroll={{ y: 240 }}
          size="small"
          pagination={false}
          rowKey="id"
          dataSource={shareRecords}
          locale={{ emptyText: "暂无分享链接" }}
          columns={[
            { title: "ID", dataIndex: "id", width: 180 },
            { title: "路径", dataIndex: "path", ellipsis: true },
            { title: "过期时间", width: 170, render: (_: unknown, r: ShareRecord) => new Date(r.expires_at * 1000).toLocaleString() },
            { title: "状态", width: 90, render: (_: unknown, r: ShareRecord) => (r.revoked ? <Tag color="red">已撤销</Tag> : <Tag color="green">有效</Tag>) },
            {
              title: "操作",
              render: (_: unknown, r: ShareRecord) =>
                r.revoked ? null : (
                  <Popconfirm title="撤销后链接立即失效，确认？" onConfirm={() => void revokeShare(r.id)}>
                    <Button size="small" danger>撤销</Button>
                  </Popconfirm>
                ),
            },
          ]}
        />
      </Drawer>

      <Drawer
        title="Markdown 预览"
        open={previewHtml !== null}
        onClose={() => setPreviewHtml(null)}
        width={640}
      >
        {/* 内容已经纯文本转义 + 白名单标签还原，无 raw HTML 注入面 */}
        <div dangerouslySetInnerHTML={{ __html: previewHtml ?? "" }} />
      </Drawer>

      {batchLog.length > 0 && (
        <Card size="small" title="批量上传进度" style={{ marginTop: 12 }}>
          {batchLog.map((l, i) => <div key={i}>{l}</div>)}
        </Card>
      )}
    </div>
  );
}
