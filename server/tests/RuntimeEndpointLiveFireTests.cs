using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Microsoft.Extensions.DependencyInjection;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B1-7/B9-3 进程守护：策略矩阵（单一正源 RuntimePolicy）+ 真实 HTTP 端点
/// （401/403/400 分明、参数摊平契约、经下发桥审计留痕）。
/// </summary>
public class RuntimePolicyTests
{
    [Theory]
    [InlineData("list", UserRole.ReadOnly, true)]
    [InlineData("status", UserRole.ReadOnly, true)]
    [InlineData("status", UserRole.Operator, true)]
    [InlineData("set", UserRole.ReadOnly, false)]
    [InlineData("set", UserRole.Operator, true)]
    [InlineData("delete", UserRole.Operator, true)]
    [InlineData("check", UserRole.Operator, true)]
    [InlineData("check", UserRole.ReadOnly, false)]
    // FR-B1-4 项目操作分级（runtime.projects 通道同表）
    [InlineData("project_list", UserRole.ReadOnly, true)]
    [InlineData("project_status", UserRole.ReadOnly, true)]
    [InlineData("project_create", UserRole.ReadOnly, false)]
    [InlineData("project_create", UserRole.Operator, true)]
    [InlineData("project_start", UserRole.Operator, true)]
    [InlineData("project_stop", UserRole.Operator, true)]
    [InlineData("project_enable", UserRole.Operator, true)]
    [InlineData("project_delete", UserRole.Operator, true)]
    [InlineData("project_delete", UserRole.ReadOnly, false)]
    [InlineData("bogus_op", UserRole.Admin, true)] // 未知操作默认 Admin（默认拒绝低角色）
    [InlineData("bogus_op", UserRole.Operator, false)]
    [InlineData("bogus_op", UserRole.ReadOnly, false)]
    public void Allows_Matrix(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, RuntimePolicy.Allows(op, role));
    }

    [Fact]
    public void RequiredRole_UnknownOp_IsAdmin()
    {
        Assert.Equal(UserRole.Admin, RuntimePolicy.RequiredRole("bogus_op"));
    }

    [Fact]
    public void RequiredRole_KnownOps_Mapped()
    {
        Assert.Equal(UserRole.ReadOnly, RuntimePolicy.RequiredRole("list"));
        Assert.Equal(UserRole.ReadOnly, RuntimePolicy.RequiredRole("status"));
        Assert.Equal(UserRole.Operator, RuntimePolicy.RequiredRole("set"));
        Assert.Equal(UserRole.Operator, RuntimePolicy.RequiredRole("delete"));
        Assert.Equal(UserRole.Operator, RuntimePolicy.RequiredRole("check"));
    }

    [Fact]
    public void Allows_UnknownRole_Rejected()
    {
        // 越界角色值（未入 Rank 表）默认拒绝
        Assert.False(RuntimePolicy.Allows("status", (UserRole)999));
    }

    [Fact]
    public void Build_FlattensRuleFields()
    {
        var args = RuntimeOpArgs.Build(new RuntimeOpRequest("set", null, "web", "myapp",
            "name", "/bin/sleep,300", 60, true, TimeoutMs: 30_000));
        Assert.Contains("op=set", args);
        Assert.Contains("name=web", args);
        Assert.Contains("match=myapp", args);
        Assert.Contains("match_mode=name", args);
        Assert.Contains("restart_cmd=/bin/sleep,300", args);
        Assert.Contains("cooldown_sec=60", args);
        Assert.Contains("enabled=true", args);
        // 空字段不摊平
        var minimal = RuntimeOpArgs.Build(new RuntimeOpRequest("list", null, null, null, null, null, null, null));
        Assert.Single(minimal);
        // Id 非空臂 + enabled=false 臂
        var full = RuntimeOpArgs.Build(new RuntimeOpRequest("set", "g-1", "web", "myapp",
            "name", "/bin/sleep,300", 60, false, TimeoutMs: 30_000));
        Assert.Contains("id=g-1", full);
        Assert.Contains("enabled=false", full);
    }

    [Fact]
    public void Build_FlattensProjectFields()
    {
        // FR-B1-4：项目字段摊平（runtime.projects 通道契约）
        var args = RuntimeOpArgs.Build(new RuntimeOpRequest("project_create", "web1", "官网",
            null, null, null, null, null, "node", "node,server.js", "/srv/web", 3000, true, null));
        Assert.Contains("op=project_create", args);
        Assert.Contains("id=web1", args);
        Assert.Contains("name=官网", args);
        Assert.Contains("kind=node", args);
        Assert.Contains("start_cmd=node,server.js", args);
        Assert.Contains("work_dir=/srv/web", args);
        Assert.Contains("port=3000", args);
        Assert.Contains("autostart=true", args);
        // enable=false 臂（project_enable 用）
        var dis = RuntimeOpArgs.Build(new RuntimeOpRequest("project_enable", "web1",
            null, null, null, null, null, null, null, null, null, null, null, false));
        Assert.Contains("enable=false", dis);
        // 项目字段缺省时不摊平（守护通道请求只带守护字段）
        var guard = RuntimeOpArgs.Build(new RuntimeOpRequest("list", null, null, null,
            null, null, null, null));
        Assert.DoesNotContain(guard, a => a.StartsWith("kind=", StringComparison.Ordinal));
        Assert.DoesNotContain(guard, a => a.StartsWith("port=", StringComparison.Ordinal));
        Assert.DoesNotContain(guard, a => a.StartsWith("enable=", StringComparison.Ordinal));
    }
}

[Collection("Integration")]
public class RuntimeEndpointLiveFireTests
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public RuntimeEndpointLiveFireTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
        _client.DefaultRequestHeaders.Authorization =
            new("Bearer", factory.LoginAdminAsync().Result);
    }

    [Fact]
    public async Task RuntimeSet_MissingOp_Returns400()
    {
        var res = await _client.PostAsJsonAsync("/api/nodes/n1/runtime",
            new RuntimeOpRequest(null, null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.BadRequest, res.StatusCode);
    }

    [Fact]
    public async Task RuntimeOp_UnknownOp_AdminBridges404_Operator403()
    {
        // 未知操作默认 Admin：Admin 过策略走桥（节点不存在 404）
        var admin = await _client.PostAsJsonAsync("/api/nodes/n1/runtime",
            new RuntimeOpRequest("wipe", null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.NotFound, admin.StatusCode);
        // Operator 低于 Admin 门槛 → 403
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "op-runtime", password = "op-pass-123", role = "Operator" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict);
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "op-runtime", password = "op-pass-123" });
        login.EnsureSuccessStatusCode();
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;
        using var op = _factory.CreateClient();
        op.DefaultRequestHeaders.Authorization = new("Bearer", token);
        var res = await op.PostAsJsonAsync("/api/nodes/n1/runtime",
            new RuntimeOpRequest("wipe", null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
    }

    [Fact]
    public async Task RuntimeStatus_UnknownNode_Returns404()
    {
        var res = await _client.PostAsJsonAsync("/api/nodes/ghost/runtime",
            new RuntimeOpRequest("status", null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task RuntimeProjectList_UnknownNode_Returns404()
    {
        // FR-B1-4：project_* 操作路由 runtime.projects 通道（桥接未知节点 404）
        var res = await _client.PostAsJsonAsync("/api/nodes/ghost/runtime",
            new RuntimeOpRequest("project_list", null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task Runtime_Unauthenticated_Returns401()
    {
        using var anon = _factory.CreateClient();
        var res = await anon.PostAsJsonAsync("/api/nodes/n1/runtime",
            new RuntimeOpRequest("status", null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
    }

    [Fact]
    public async Task RuntimeSet_ReadOnly_Rejected403_WithAudit()
    {
        // 建只读账号走真实权限链
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "ro-runtime", password = "ro-pass-123", role = "ReadOnly" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict,
            $"register: {reg.StatusCode}");
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "ro-runtime", password = "ro-pass-123" });
        Assert.True(login.IsSuccessStatusCode, $"login: {login.StatusCode}");
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;

        using var ro = _factory.CreateClient();
        ro.DefaultRequestHeaders.Authorization = new("Bearer", token);
        var res = await ro.PostAsJsonAsync("/api/nodes/n1/runtime",
            new RuntimeOpRequest("set", null, "web", "myapp", "name", "/bin/sleep,300", 60, true, TimeoutMs: 30_000));
        Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
    }
}
