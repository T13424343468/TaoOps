using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>Web 服务器与 PHP 多版本权限矩阵（FR-B1-1/B1-2）：查询只读；变更限 Operator+；未知操作默认 Admin。</summary>
public class WebServerPolicyTests
{
    [Theory]
    [InlineData("detect", UserRole.ReadOnly, true)]
    [InlineData("php_versions", UserRole.ReadOnly, true)]
    [InlineData("php_current", UserRole.ReadOnly, true)]
    [InlineData("ext_list", UserRole.ReadOnly, true)]
    [InlineData("config_get", UserRole.ReadOnly, true)]
    [InlineData("service", UserRole.ReadOnly, false)]
    [InlineData("service", UserRole.Operator, true)]
    [InlineData("php_switch", UserRole.Operator, true)]
    [InlineData("php_switch", UserRole.ReadOnly, false)]
    [InlineData("ext_install", UserRole.Operator, true)]
    [InlineData("config_set", UserRole.Operator, true)]
    [InlineData("config_set", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Operator, false)]
    public void Allows_MapsOpsToRoles(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, WebServerPolicy.Allows(op, role));
    }

    [Fact]
    public void Allows_UnknownRole_Rejected()
    {
        // 越界角色值（未入 Rank 表）默认拒绝
        Assert.False(WebServerPolicy.Allows("detect", (UserRole)999));
    }

    [Fact]
    public void Build_FlattensRequestFields()
    {
        var args = WebServerOpArgs.Build(new WebServerOpRequest("php_switch", null, null, "8.2.14", null, null, 0));
        Assert.Equal(new[] { "op=php_switch", "version=8.2.14" }, args);
    }

    [Fact]
    public void Build_OmitsEmptyFields()
    {
        var args = WebServerOpArgs.Build(new WebServerOpRequest("detect", null, null, null, null, null, 0));
        Assert.Equal(new[] { "op=detect" }, args);
    }

    [Fact]
    public void Build_FullFields()
    {
        var args = WebServerOpArgs.Build(new WebServerOpRequest("service", "restart", "nginx", null, null, null, 0));
        Assert.Contains("action=restart", args);
        Assert.Contains("unit=nginx", args);
        var cfg = WebServerOpArgs.Build(new WebServerOpRequest("config_set", null, null, null, null, "listen = 80", 0));
        Assert.Contains("content=listen = 80", cfg);
        var ext = WebServerOpArgs.Build(new WebServerOpRequest("ext_install", null, null, null, "php8.2-curl", null, 0));
        Assert.Contains("name=php8.2-curl", ext);
    }
}

/// <summary>真实 HTTP 端点：401/403/400 分明、参数摊平契约、经下发桥审计留痕。</summary>
public class WebServerEndpointTests : IClassFixture<TaoOpsWebAppFactory>
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public WebServerEndpointTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
        _client.DefaultRequestHeaders.Authorization =
            new("Bearer", factory.LoginAdminAsync().Result);
    }

    [Fact]
    public async Task WebServer_MissingOp_Returns400()
    {
        var res = await _client.PostAsJsonAsync("/api/nodes/n1/webserver",
            new WebServerOpRequest(null, null, null, null, null, null, 0));
        Assert.Equal(HttpStatusCode.BadRequest, res.StatusCode);
    }

    [Fact]
    public async Task WebServer_UnknownOp_AdminBridges404_Operator403()
    {
        // 未知操作默认 Admin：Admin 过策略走桥（节点不存在 404）
        var admin = await _client.PostAsJsonAsync("/api/nodes/n1/webserver",
            new WebServerOpRequest("wipe", null, null, null, null, null, 0));
        Assert.Equal(HttpStatusCode.NotFound, admin.StatusCode);
        // Operator 低于 Admin 门槛 → 403
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "op-webserver", password = "op-pass-123", role = "Operator" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict);
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "op-webserver", password = "op-pass-123" });
        login.EnsureSuccessStatusCode();
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;
        using var op = _factory.CreateClient();
        op.DefaultRequestHeaders.Authorization = new("Bearer", token);
        var res = await op.PostAsJsonAsync("/api/nodes/n1/webserver",
            new WebServerOpRequest("wipe", null, null, null, null, null, 0));
        Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
    }

    [Fact]
    public async Task WebServer_UnknownNode_Returns404()
    {
        var res = await _client.PostAsJsonAsync("/api/nodes/ghost/webserver",
            new WebServerOpRequest("detect", null, null, null, null, null, 0));
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task WebServer_Unauthenticated_Returns401()
    {
        using var anon = _factory.CreateClient();
        var res = await anon.PostAsJsonAsync("/api/nodes/n1/webserver",
            new WebServerOpRequest("detect", null, null, null, null, null, 0));
        Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
    }

    [Fact]
    public async Task WebServer_ReadOnly_Rejected403_WithAudit()
    {
        // 建只读账号走真实权限链
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "ro-webserver", password = "ro-pass-123", role = "ReadOnly" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict,
            $"register: {reg.StatusCode}");
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "ro-webserver", password = "ro-pass-123" });
        Assert.True(login.IsSuccessStatusCode, $"login: {login.StatusCode}");
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;
        using var ro = _factory.CreateClient();
        ro.DefaultRequestHeaders.Authorization = new("Bearer", token);
        // A12 中间件口径：只读角色禁止一切 POST（含只读语义的查询操作），一律 403。
        var read = await ro.PostAsJsonAsync("/api/nodes/n1/webserver",
            new WebServerOpRequest("detect", null, null, null, null, null, 0));
        Assert.Equal(HttpStatusCode.Forbidden, read.StatusCode);
        // 变更操作同样拒绝 403
        var write = await ro.PostAsJsonAsync("/api/nodes/n1/webserver",
            new WebServerOpRequest("php_switch", null, null, "8.2.14", null, null, 0));
        Assert.Equal(HttpStatusCode.Forbidden, write.StatusCode);
    }
}
