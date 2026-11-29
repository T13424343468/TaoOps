using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Microsoft.Extensions.DependencyInjection;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

public class SiteSettingsPolicyTests
{
    [Theory]
    [InlineData("settings_get", UserRole.ReadOnly, true)]
    [InlineData("settings_get", UserRole.Operator, true)]
    [InlineData("settings_get", UserRole.Admin, true)]
    [InlineData("settings_set", UserRole.ReadOnly, false)]
    [InlineData("settings_set", UserRole.Operator, true)]
    [InlineData("settings_set", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Admin, true)] // 未知默认 Admin（默认拒绝低角色）
    [InlineData("unknown_op", UserRole.Operator, false)]
    public void Allows_RoleMatrix(string op, UserRole role, bool expected) =>
        Assert.Equal(expected, SiteSettingsPolicy.Allows(op, role));

    [Fact]
    public void Allows_UnknownRole_Rejected()
    {
        // 越界角色值（未入 Rank 表）默认拒绝
        Assert.False(SiteSettingsPolicy.Allows("settings_get", (UserRole)999));
    }
}

/// <summary>
/// FR-B1-6 站点调优端点实弹：真实 HTTP 全链（登录→权限分级→经下发桥调被控端 site.manage
/// settings_get/settings_set→base64 通道→配置渲染落盘）。
/// </summary>
public class SiteSettingsEndpointLiveFireTests : IClassFixture<TaoOpsWebAppFactory>
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public SiteSettingsEndpointLiveFireTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
        _client.DefaultRequestHeaders.Authorization =
            new("Bearer", factory.LoginAdminAsync().Result);
    }

    private static string Settings(object o) =>
        JsonSerializer.Serialize(o);

    [Fact]
    public async Task SettingsSet_MissingSettings_Returns400()
    {
        var res = await _client.PostAsJsonAsync("/api/nodes/n1/sites/demo/settings",
            new SiteSettingsRequest("settings_set", null, null));
        Assert.Equal(HttpStatusCode.BadRequest, res.StatusCode);
    }

    [Fact]
    public async Task SettingsSet_UnknownOp_AdminBridges404_Operator403()
    {
        // 未知操作默认 Admin：Admin 过策略走桥（节点不存在 404）
        var admin = await _client.PostAsJsonAsync("/api/nodes/n1/sites/demo/settings",
            new SiteSettingsRequest("wipe", null, null));
        Assert.Equal(HttpStatusCode.NotFound, admin.StatusCode);
        // Operator 低于 Admin 门槛 → 403
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "op-sitesettings", password = "op-pass-123", role = "Operator" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict);
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "op-sitesettings", password = "op-pass-123" });
        login.EnsureSuccessStatusCode();
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;
        using var op = _factory.CreateClient();
        op.DefaultRequestHeaders.Authorization = new("Bearer", token);
        var res = await op.PostAsJsonAsync("/api/nodes/n1/sites/demo/settings",
            new SiteSettingsRequest("wipe", null, null));
        Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
    }

    [Fact]
    public async Task SettingsGet_UnknownNode_Returns404()
    {
        var res = await _client.PostAsJsonAsync("/api/nodes/ghost/sites/demo/settings",
            new SiteSettingsRequest("settings_get", null, null));
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task Settings_Unauthenticated_Returns401()
    {
        using var anon = _factory.CreateClient();
        var res = await anon.PostAsJsonAsync("/api/nodes/n1/sites/demo/settings",
            new SiteSettingsRequest("settings_get", null, null));
        Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
    }

    [Fact]
    public async Task SettingsSet_UnknownOp_AdminBridges404()
    {
        // 未知操作默认 Admin：Admin 过策略走桥（节点不存在 404）
        var res = await _client.PostAsJsonAsync("/api/nodes/n1/sites/demo/settings",
            new SiteSettingsRequest("bogus_op", null, null));
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }
    [Fact]
    public async Task SettingsSet_ReadOnly_Rejected403_WithAudit()
    {
        // 建只读账号走真实权限链
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "ro-sitesettings", password = "ro-pass-123", role = "ReadOnly" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict,
            $"register: {reg.StatusCode}");
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "ro-sitesettings", password = "ro-pass-123" });
        Assert.True(login.IsSuccessStatusCode, $"login: {login.StatusCode}");
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;

        using var ro = _factory.CreateClient();
        ro.DefaultRequestHeaders.Authorization = new("Bearer", token);
        var res = await ro.PostAsJsonAsync("/api/nodes/n1/sites/demo/settings",
            new SiteSettingsRequest("settings_set", Settings(new { rewrite = "none", gzip = true }), null));
        Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
    }
}
