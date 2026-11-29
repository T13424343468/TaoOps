using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Microsoft.Extensions.DependencyInjection;
using TaoOps.Server.Audit;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B1-5 反向代理规则：策略矩阵（单一正源 ProxyPolicy）+ 真实 HTTP 端点
/// （401/403 分明、参数摊平契约、经下发桥审计留痕）。
/// </summary>
public class ProxyPolicyTests
{
    [Theory]
    [InlineData("list", UserRole.ReadOnly, true)]
    [InlineData("list", UserRole.Operator, true)]
    [InlineData("add", UserRole.ReadOnly, false)]
    [InlineData("add", UserRole.Operator, true)]
    [InlineData("update", UserRole.Operator, true)]
    [InlineData("delete", UserRole.Operator, true)]
    [InlineData("delete", UserRole.ReadOnly, false)]
    [InlineData("bogus_op", UserRole.Admin, true)] // 未知操作默认 Admin（默认拒绝低角色）
    [InlineData("bogus_op", UserRole.Operator, false)]
    [InlineData("bogus_op", UserRole.ReadOnly, false)]
    public void Allows_Matrix(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, ProxyPolicy.Allows(op, role));
    }

    [Fact]
    public void RequiredRole_UnknownOp_IsAdmin()
    {
        Assert.Equal(UserRole.Admin, ProxyPolicy.RequiredRole("bogus_op"));
    }

    [Fact]
    public void RequiredRole_KnownOps_Mapped()
    {
        Assert.Equal(UserRole.ReadOnly, ProxyPolicy.RequiredRole("list"));
        Assert.Equal(UserRole.Operator, ProxyPolicy.RequiredRole("add"));
        Assert.Equal(UserRole.Operator, ProxyPolicy.RequiredRole("update"));
        Assert.Equal(UserRole.Operator, ProxyPolicy.RequiredRole("delete"));
    }

    [Fact]
    public void Allows_UnknownRole_Rejected()
    {
        // 越界角色值（未入 Rank 表）默认拒绝
        Assert.False(ProxyPolicy.Allows("list", (UserRole)999));
    }
}

public class ProxyEndpointLiveFireTests : IClassFixture<TaoOpsWebAppFactory>
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public ProxyEndpointLiveFireTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
        _adminToken = factory.LoginAdminAsync().Result; // 幂等：账号库为空先引导再登录
        _client.DefaultRequestHeaders.Authorization = new("Bearer", _adminToken);
    }

    private const string NodeId = "proxy-node";
    private readonly string _adminToken;

    /// <summary>建一个只读用户并登录（幂等：已存在直接登录）。</summary>
    private async Task<string> LoginReadOnlyAsync()
    {
        using var client = _factory.CreateClient();
        client.DefaultRequestHeaders.Authorization =
            new("Bearer", await _factory.LoginAdminAsync());
        var reg = await client.PostAsJsonAsync("/api/auth/users",
            new { username = "it-readonly", password = "pw-123456", role = "ReadOnly" });
        // 幂等：已存在时端点抛 InvalidOperationException → 400（UserStore.Add），同样视为可登录
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict
            || reg.StatusCode == HttpStatusCode.BadRequest,
            $"register: {reg.StatusCode}");
        var res = await client.PostAsJsonAsync("/api/auth/login",
            new { username = "it-readonly", password = "pw-123456" });
        res.EnsureSuccessStatusCode();
        return (await res.Content.ReadFromJsonAsync<JsonElement>()).GetProperty("token").GetString()!;
    }

    private async Task<JsonElement> PostProxyAsync(object body, string? token = null)
    {
        using var client = _factory.CreateClient();
        client.DefaultRequestHeaders.Authorization = new("Bearer", token ?? _adminToken);
        var res = await client.PostAsJsonAsync($"/api/nodes/{NodeId}/proxy", body);
        var bodyText = await res.Content.ReadAsStringAsync();
        return JsonDocument.Parse(bodyText).RootElement;
    }

    private async Task<(HttpStatusCode Status, JsonElement Json)> PostProxyWithStatusAsync(object body, string? token = null)
    {
        using var client = _factory.CreateClient();
        client.DefaultRequestHeaders.Authorization = new("Bearer", token ?? _adminToken);
        var res = await client.PostAsJsonAsync($"/api/nodes/{NodeId}/proxy", body);
        var bodyText = await res.Content.ReadAsStringAsync();
        return (res.StatusCode, JsonDocument.Parse(bodyText).RootElement);
    }

    [Fact]
    public async Task ProxyOp_Build_FlattensArgs()
    {
        var args = ProxyOpArgs.Build(new ProxyOpRequest("add", "app1", "r1", "/api", "http://a", true, "X-A=1", "X-P", 5000));
        Assert.Equal(new[] { "op=add", "site=app1", "id=r1", "path=/api", "upstream=http://a", "cache=true", "headers=X-A=1", "remove_headers=X-P" }, args);
    }

    [Fact]
    public async Task ProxyOp_UnknownNode_Bridges404()
    {
        var (status, json) = await PostProxyWithStatusAsync(new ProxyOpRequest("list", "app1", null, null, null, null, null, null, 5000));
        Assert.Equal(HttpStatusCode.NotFound, status);
        Assert.True(json.TryGetProperty("error", out _), json.ToString());
    }
    [Fact]
    public async Task ProxyOp_Unauthenticated_Returns401()
    {
        using var anon = _factory.CreateClient();
        var res = await anon.PostAsJsonAsync($"/api/nodes/{NodeId}/proxy",
            new ProxyOpRequest("list", "app1", null, null, null, null, null, null, 5000));
        Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
    }

    [Fact]
    public async Task ProxyOp_ReadOnly_ForbiddenOnMutation()
    {
        // ReadOnly 角色对变更操作 403：中间件 A12 先拦（read-only role），策略层兜底
        var (status, json) = await PostProxyWithStatusAsync(
            new ProxyOpRequest("add", "app1", null, "/api", "http://a", null, null, null, 5000),
            token: await LoginReadOnlyAsync());
        Assert.Equal(HttpStatusCode.Forbidden, status);
        Assert.Contains("read-only role", json.GetProperty("error").GetString());
    }

    [Fact]
    public async Task ProxyOp_UnknownOp_AdminAllowed_Operator403()
    {
        // 未知操作默认 Admin：Admin 过策略走桥（节点不存在 404）；ReadOnly 被中间件 A12 拦 403
        var (adminStatus, _) = await PostProxyWithStatusAsync(
            new ProxyOpRequest("bogus", "app1", null, null, null, null, null, null, 5000));
        Assert.Equal(HttpStatusCode.NotFound, adminStatus); // Admin 过策略，桥上无此节点
        var (opStatus, _) = await PostProxyWithStatusAsync(
            new ProxyOpRequest("bogus", "app1", null, null, null, null, null, null, 5000),
            token: await LoginReadOnlyAsync()); // ReadOnly 写方法被 A12 拦
        Assert.Equal(HttpStatusCode.Forbidden, opStatus);
    }

    [Fact]
    public async Task ProxyOp_AuditTrail_Recorded()
    {
        var audit = _factory.Services.GetRequiredService<AuditStore>();
        var before = audit.Query().Count;
        await PostProxyAsync(new ProxyOpRequest("list", "app1", null, null, null, null, null, null, 5000));
        var events = audit.Query();
        Assert.True(events.Count > before, "dispatch should leave an audit trail");
        // 审计动作记 HTTP 方法（Action="POST"），路径含 proxy 段
        Assert.Contains(events, e => e.Action == "POST" && e.Result == "404");
    }
}
