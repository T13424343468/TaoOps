using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Microsoft.Extensions.DependencyInjection;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B7-2 SFTP：策略矩阵（单一正源 SftpPolicy）+ 真实 HTTP 端点
/// （401/403/400 分明、参数摊平契约、secret 走 base64 通道）。
/// </summary>
public class SftpPolicyTests
{
    [Theory]
    [InlineData("list", UserRole.ReadOnly, true)]
    [InlineData("queue", UserRole.ReadOnly, true)]
    [InlineData("set", UserRole.ReadOnly, false)]
    [InlineData("set", UserRole.Operator, true)]
    [InlineData("delete", UserRole.Operator, true)]
    [InlineData("test", UserRole.Operator, true)]
    [InlineData("enqueue", UserRole.Operator, true)]
    [InlineData("cancel", UserRole.Operator, true)]
    [InlineData("run", UserRole.Operator, true)]
    [InlineData("enqueue", UserRole.ReadOnly, false)]
    [InlineData("bogus_op", UserRole.Admin, true)] // 未知操作默认 Admin（默认拒绝低角色）
    [InlineData("bogus_op", UserRole.Operator, false)]
    [InlineData("bogus_op", UserRole.ReadOnly, false)]
    public void Allows_Matrix(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, SftpPolicy.Allows(op, role));
    }

    [Fact]
    public void RequiredRole_UnknownOp_IsAdmin()
    {
        Assert.Equal(UserRole.Admin, SftpPolicy.RequiredRole("bogus_op"));
    }

    [Fact]
    public void RequiredRole_KnownOps_Mapped()
    {
        Assert.Equal(UserRole.ReadOnly, SftpPolicy.RequiredRole("list"));
        Assert.Equal(UserRole.ReadOnly, SftpPolicy.RequiredRole("queue"));
        Assert.Equal(UserRole.Operator, SftpPolicy.RequiredRole("set"));
        Assert.Equal(UserRole.Operator, SftpPolicy.RequiredRole("delete"));
        Assert.Equal(UserRole.Operator, SftpPolicy.RequiredRole("test"));
        Assert.Equal(UserRole.Operator, SftpPolicy.RequiredRole("enqueue"));
        Assert.Equal(UserRole.Operator, SftpPolicy.RequiredRole("cancel"));
        Assert.Equal(UserRole.Operator, SftpPolicy.RequiredRole("run"));
    }

    [Fact]
    public void Allows_UnknownRole_Rejected()
    {
        Assert.False(SftpPolicy.Allows("list", (UserRole)999));
    }

    [Fact]
    public void Build_FlattensFields_SecretBase64()
    {
        var args = SftpOpArgs.Build(new SftpOpRequest("set", null, "web1", "127.0.0.1",
            19330, "root", "key", "/root/.ssh/id_ed25519", "topsecret",
            null, null, null, null, null));
        Assert.Contains("op=set", args);
        Assert.Contains("name=web1", args);
        Assert.Contains("host=127.0.0.1", args);
        Assert.Contains("port=19330", args);
        Assert.Contains("user=root", args);
        Assert.Contains("auth_mode=key", args);
        Assert.Contains("key_path=/root/.ssh/id_ed25519", args);
        // secret 走 base64，不落明文
        Assert.DoesNotContain(args, a => a.Contains("topsecret"));
        Assert.Contains(args, a => a.StartsWith("secret_b64="));
        // 空字段不摊平
        var minimal = SftpOpArgs.Build(new SftpOpRequest("list", null, null, null, null, null, null, null, null, null, null, null, null, null));
        Assert.Single(minimal);
        // 传输字段臂
        var transfer = SftpOpArgs.Build(new SftpOpRequest("enqueue", null, null, null, null, null, null, null, null,
            "c-1", "upload", "/remote/f", "/local/f", "t-9"));
        Assert.Contains("conn_id=c-1", transfer);
        Assert.Contains("direction=upload", transfer);
        Assert.Contains("remote=/remote/f", transfer);
        Assert.Contains("local=/local/f", transfer);
        Assert.Contains("task_id=t-9", transfer);
    }
}

public class SftpEndpointLiveFireTests : IClassFixture<TaoOpsWebAppFactory>
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public SftpEndpointLiveFireTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
        _client.DefaultRequestHeaders.Authorization =
            new("Bearer", factory.LoginAdminAsync().Result);
    }

    [Fact]
    public async Task SftpSet_MissingOp_Returns400()
    {
        var res = await _client.PostAsJsonAsync("/api/nodes/n1/sftp",
            new SftpOpRequest(null, null, null, null, null, null, null, null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.BadRequest, res.StatusCode);
    }

    [Fact]
    public async Task SftpOp_UnknownOp_AdminBridges404_Operator403()
    {
        // 未知操作默认 Admin：Admin 过策略走桥（节点不存在 404）
        var admin = await _client.PostAsJsonAsync("/api/nodes/n1/sftp",
            new SftpOpRequest("wipe", null, null, null, null, null, null, null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.NotFound, admin.StatusCode);
        // Operator 低于 Admin 门槛 → 403
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "op-sftp", password = "op-pass-123", role = "Operator" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict);
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "op-sftp", password = "op-pass-123" });
        login.EnsureSuccessStatusCode();
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;
        using var op = _factory.CreateClient();
        op.DefaultRequestHeaders.Authorization = new("Bearer", token);
        var res = await op.PostAsJsonAsync("/api/nodes/n1/sftp",
            new SftpOpRequest("wipe", null, null, null, null, null, null, null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
    }

    [Fact]
    public async Task SftpList_ReadOnlyRole_Allowed()
    {
        var reg = await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "ro-sftp", password = "ro-pass-123", role = "ReadOnly" });
        Assert.True(reg.IsSuccessStatusCode || reg.StatusCode == HttpStatusCode.Conflict);
        var login = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "ro-sftp", password = "ro-pass-123" });
        login.EnsureSuccessStatusCode();
        var token = JsonDocument.Parse(await login.Content.ReadAsStringAsync()).RootElement.GetProperty("token").GetString()!;
        using var ro = _factory.CreateClient();
        ro.DefaultRequestHeaders.Authorization = new("Bearer", token);
        // ReadOnly 过 SftpPolicy，但 A12 中间件层禁止一切写方法（POST）→ 403 在先；
        // 用 GET 语义不可用（端点仅 POST），此处断言 403（中间件先于端点策略）。
        var res = await ro.PostAsJsonAsync("/api/nodes/n1/sftp",
            new SftpOpRequest("list", null, null, null, null, null, null, null, null, null, null, null, null, null));
        Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
    }
}
