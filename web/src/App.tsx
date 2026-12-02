import { useEffect, useState } from "react";
import { Form, Input, Layout, Menu, Modal, Typography, Button, message } from "antd";
import { useLocation, useNavigate } from "react-router-dom";
import { api, logout, me, type AuthUser } from "./api/client";
import { useTheme } from "./theme";
import { NAV } from "./nav";
import TabShell from "./TabShell";

const { Header, Sider, Content } = Layout;

// 改密码（backlog F2）：真连 POST /api/auth/change-password，旧密码校验 + 新密码 ≥8 位。
function ChangePasswordModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [form] = Form.useForm();
  const [busy, setBusy] = useState(false);
  const [msg, contextHolder] = message.useMessage();

  const submit = async () => {
    const v = await form.validateFields();
    setBusy(true);
    try {
      await api("/api/auth/change-password", {
        method: "POST",
        body: JSON.stringify({ oldPassword: v.oldPassword, newPassword: v.newPassword }),
      });
      msg.success("密码已修改，请用新密码重新登录");
      form.resetFields();
      onClose();
      setTimeout(() => { void logout().then(() => window.location.reload()); }, 1200);
    } catch (e) {
      msg.error(`修改失败：${(e as Error).message}`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title="修改密码"
      open={open}
      onCancel={onClose}
      onOk={() => void submit()}
      confirmLoading={busy}
      okText="修改"
      destroyOnHidden
    >
      {contextHolder}
      <Form form={form} layout="vertical">
        <Form.Item name="oldPassword" label="当前密码" rules={[{ required: true, message: "请输入当前密码" }]}>
          <Input.Password />
        </Form.Item>
        <Form.Item name="newPassword" label="新密码" rules={[
          { required: true, message: "请输入新密码" },
          { min: 8, message: "至少 8 位" },
        ]}>
          <Input.Password />
        </Form.Item>
        <Form.Item name="confirm" label="确认新密码" dependencies={["newPassword"]} rules={[
          { required: true, message: "请再次输入新密码" },
          ({ getFieldValue }) => ({
            validator: (_, val) => (val === getFieldValue("newPassword") ? Promise.resolve() : Promise.reject(new Error("两次输入不一致"))),
          }),
        ]}>
          <Input.Password />
        </Form.Item>
      </Form>
    </Modal>
  );
}

export default function AppShell({ user, onLogout }: { user: AuthUser; onLogout: () => void }) {
  const nav = useNavigate();
  const loc = useLocation();
  const [collapsed, setCollapsed] = useState(false);
  const [pwdOpen, setPwdOpen] = useState(false);
  const { theme } = useTheme();

  return (
    <Layout style={{ height: "100vh", overflow: "hidden" }}>
      <Sider
        collapsible
        collapsed={collapsed}
        onCollapse={setCollapsed}
        style={{ height: "100vh", overflowY: "auto", scrollbarWidth: "thin" }}
      >
        <div style={{ color: "#fff", textAlign: "center", padding: 16, fontWeight: 700 }}>TaoOps</div>
        <Menu theme={theme.dark_mode ? "dark" : "light"} mode="inline" selectedKeys={[loc.pathname]} items={NAV}
          onClick={({ key }) => { if (String(key).startsWith("/")) nav(String(key)); }} />
      </Sider>
      <Layout>
        <Header style={{ background: "var(--taoops-card, #fff)", display: "flex", justifyContent: "space-between", alignItems: "center", paddingInline: 24 }}>
          <Typography.Text strong>TaoOps 服务器运维面板</Typography.Text>
          <span>
            <Typography.Text type="secondary" style={{ marginRight: 12 }}>{user.username} · {user.role}</Typography.Text>
            <Button size="small" style={{ marginRight: 8 }} onClick={() => setPwdOpen(true)}>改密码</Button>
            <Button size="small" onClick={async () => { await logout(); onLogout(); }}>退出</Button>
          </span>
        </Header>
        {/* 滚动原则（老板令）：哪个容器内的元素就在哪个容器内滚——整页不滚，
            侧栏菜单在侧栏内滚，页签内容在内容区内滚，表格表头 sticky 粘顶。 */}
        <Content style={{ margin: 16, overflowY: "auto", scrollbarWidth: "thin" }}>
          {/* FR-B12-1：页签壳替代单页 Outlet，keep-alive 多开。 */}
          <TabShell />
        </Content>
      </Layout>
      <ChangePasswordModal open={pwdOpen} onClose={() => setPwdOpen(false)} />
    </Layout>
  );
}

export function useAuthGate(): { state: "loading" | "anon" | "authed"; user: AuthUser | null; refresh: () => void } {
  const [state, setState] = useState<"loading" | "anon" | "authed">("loading");
  const [user, setUser] = useState<AuthUser | null>(null);
  const [tick, setTick] = useState(0);

  useEffect(() => {
    const t = localStorage.getItem("taoops_token");
    if (!t) { setState("anon"); return; }
    me().then((u) => { setUser(u); setState("authed"); })
      .catch(() => { localStorage.removeItem("taoops_token"); setState("anon"); });
  }, [tick]);

  return { state, user, refresh: () => setTick((x) => x + 1) };
}
