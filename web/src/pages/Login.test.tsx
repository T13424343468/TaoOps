import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, waitFor, fireEvent, cleanup } from "@testing-library/react";
import LoginPage from "./Login";
import { TotpRequiredError } from "../api/client";

// 登录页前端行为：密码登录、TOTP 二次校验、首次初始化、锁定与失败提示。
vi.mock("../api/client", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../api/client")>();
  return {
    ...orig,
    login: vi.fn(),
    totpVerify: vi.fn(),
    bootstrap: vi.fn(),
  };
});

import { login, totpVerify, bootstrap } from "../api/client";
const mockLogin = login as unknown as ReturnType<typeof vi.fn>;
const mockTotp = totpVerify as unknown as ReturnType<typeof vi.fn>;
const mockBootstrap = bootstrap as unknown as ReturnType<typeof vi.fn>;

afterEach(cleanup);

beforeEach(() => {
  mockLogin.mockReset();
  mockTotp.mockReset();
  mockBootstrap.mockReset();
});

function fillAndSubmit(user: string, pass: string) {
  fireEvent.change(screen.getByLabelText("用户名"), { target: { value: user } });
  fireEvent.change(screen.getByLabelText("密码"), { target: { value: pass } });
  // 限定按钮元素，避开「登录」页签文案
  const btn = screen.getAllByText("登录", { normalizer: (s) => s.replace(/\s+/g, "") })
    .find((el) => el.closest("button"));
  expect(btn).toBeTruthy();
  fireEvent.click(btn as HTMLElement);
}

describe("LoginPage", () => {
  it("successful login calls onLogin", async () => {
    const onLogin = vi.fn();
    render(<LoginPage onLogin={onLogin} />);
    fillAndSubmit("admin", "secret123");
    await waitFor(() => expect(onLogin).toHaveBeenCalledTimes(1));
    expect(mockLogin).toHaveBeenCalledWith("admin", "secret123");
  });

  it("failed login shows error alert", async () => {
    const onLogin = vi.fn();
    mockLogin.mockRejectedValue(new Error("bad credentials"));
    render(<LoginPage onLogin={onLogin} />);
    fillAndSubmit("admin", "wrong");
    await waitFor(() => expect(screen.getByText("登录失败：bad credentials")).toBeTruthy());
    expect(onLogin).not.toHaveBeenCalled();
  });

  it("locked account shows friendly lockout message", async () => {
    const onLogin = vi.fn();
    mockLogin.mockRejectedValue(new Error("account locked"));
    render(<LoginPage onLogin={onLogin} />);
    fillAndSubmit("admin", "wrong");
    await waitFor(() => expect(screen.getByText("失败次数过多，账号已临时锁定，请稍后再试")).toBeTruthy());
  });

  it("totp_required switches to verification form and verifies", async () => {
    const onLogin = vi.fn();
    mockLogin.mockRejectedValue(new TotpRequiredError());
    render(<LoginPage onLogin={onLogin} />);
    fillAndSubmit("admin", "secret123");
    await waitFor(() => expect(screen.getByText(/账号已启用两步验证/)).toBeTruthy());
    mockTotp.mockResolvedValue({ username: "admin", role: "Admin" });
    fireEvent.change(screen.getByLabelText("动态码"), { target: { value: "123456" } });
    fireEvent.click(screen.getByText("验证并登录", { normalizer: (s) => s.replace(/\s+/g, "") }));
    await waitFor(() => expect(onLogin).toHaveBeenCalledTimes(1));
    expect(mockTotp).toHaveBeenCalledWith("admin", "123456");
  });

  it("totp verify failure shows error and stays on form", async () => {
    const onLogin = vi.fn();
    mockLogin.mockRejectedValue(new TotpRequiredError());
    render(<LoginPage onLogin={onLogin} />);
    fillAndSubmit("admin", "secret123");
    await waitFor(() => expect(screen.getByText(/账号已启用两步验证/)).toBeTruthy());
    mockTotp.mockRejectedValue(new Error("bad code"));
    fireEvent.change(screen.getByLabelText("动态码"), { target: { value: "000000" } });
    fireEvent.click(screen.getByText("验证并登录", { normalizer: (s) => s.replace(/\s+/g, "") }));
    await waitFor(() => expect(screen.getByText("二次校验失败：bad code")).toBeTruthy());
    expect(onLogin).not.toHaveBeenCalled();
  });

  it("back from totp returns to login form", async () => {
    const onLogin = vi.fn();
    mockLogin.mockRejectedValue(new TotpRequiredError());
    render(<LoginPage onLogin={onLogin} />);
    fillAndSubmit("admin", "secret123");
    await waitFor(() => expect(screen.getByText(/账号已启用两步验证/)).toBeTruthy());
    fireEvent.click(screen.getByText("返回重新登录", { normalizer: (s) => s.replace(/\s+/g, "") }));
    await waitFor(() => expect(screen.getByLabelText("用户名")).toBeTruthy());
  });

  it("bootstrap creates admin and logs in", async () => {
    const onLogin = vi.fn();
    render(<LoginPage onLogin={onLogin} />);
    // 切到首次初始化页签
    fireEvent.click(screen.getByText("首次初始化"));
    await waitFor(() => expect(screen.getByLabelText("管理员用户名")).toBeTruthy());
    // antd Tabs 两个面板的输入框同名（id=username/password），getByLabelText 命中登录表单的；
    // 直接在 bootstrap 表单（含「创建并登录」按钮的 form）内取输入框填写。
    const bForm = Array.from(document.querySelectorAll("form"))
      .find((f) => f.textContent?.includes("创建并登录"));
    expect(bForm).toBeTruthy();
    const inputs = (bForm as HTMLFormElement).querySelectorAll("input");
    fireEvent.change(inputs[0], { target: { value: "boss" } });
    fireEvent.change(inputs[1], { target: { value: "longsecret1" } });
    fireEvent.click(screen.getByText("创建并登录", { normalizer: (s) => s.replace(/\s+/g, "") }));
    await waitFor(() => expect(onLogin).toHaveBeenCalledTimes(1));
    expect(mockBootstrap).toHaveBeenCalledWith("boss", "longsecret1");
    expect(mockLogin).toHaveBeenCalledWith("boss", "longsecret1");
  });

  it("bootstrap failure shows error", async () => {
    const onLogin = vi.fn();
    render(<LoginPage onLogin={onLogin} />);
    fireEvent.click(screen.getByText("首次初始化"));
    await waitFor(() => expect(screen.getByLabelText("管理员用户名")).toBeTruthy());
    mockBootstrap.mockRejectedValue(new Error("users exist"));
    const bForm = Array.from(document.querySelectorAll("form"))
      .find((f) => f.textContent?.includes("创建并登录"));
    expect(bForm).toBeTruthy();
    const inputs = (bForm as HTMLFormElement).querySelectorAll("input");
    fireEvent.change(inputs[0], { target: { value: "boss" } });
    fireEvent.change(inputs[1], { target: { value: "longsecret1" } });
    fireEvent.click(screen.getByText("创建并登录", { normalizer: (s) => s.replace(/\s+/g, "") }));
    await waitFor(() => expect(screen.getByText("初始化失败：users exist")).toBeTruthy());
    expect(onLogin).not.toHaveBeenCalled();
  });
});
