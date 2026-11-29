using System.Net;
using System.Net.Http.Json;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B1-3 phpMyAdmin 权限矩阵：pma_status/pma_entry=ReadOnly+；
/// pma_deploy/pma_remove=Admin；未知操作默认拒绝。
/// </summary>
public class DbPmaPolicyTests
{
    [Theory]
    [InlineData("pma_status", UserRole.ReadOnly, true)]
    [InlineData("pma_status", UserRole.Operator, true)]
    [InlineData("pma_status", UserRole.Admin, true)]
    [InlineData("pma_entry", UserRole.ReadOnly, true)]
    [InlineData("pma_entry", UserRole.Operator, true)]
    [InlineData("pma_deploy", UserRole.ReadOnly, false)]
    [InlineData("pma_deploy", UserRole.Operator, false)]
    [InlineData("pma_deploy", UserRole.Admin, true)]
    [InlineData("pma_remove", UserRole.Admin, true)]
    [InlineData("pma_remove", UserRole.Operator, false)]
    public void Matrix_MatchesContract(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, DbPolicy.Allows(op, role));
    }

    [Fact]
    public void Build_FlattensFields()
    {
        var args = DbPmaArgs.Build(new DbPmaRequest("pma_deploy", "/tmp/rel", "5.2.1", 5000));
        Assert.Equal(new[] { "op=pma_deploy", "source=/tmp/rel", "version=5.2.1" }, args);

        var minimal = DbPmaArgs.Build(new DbPmaRequest("pma_status", null, null, 5000));
        Assert.Equal(new[] { "op=pma_status" }, minimal);
    }
}

/// <summary>FR-B1-3 phpMyAdmin 端点集成测试：401/403/派发口径。</summary>
[Collection("Integration")]
public class DbPmaEndpointsTests
{
    private readonly TaoOpsWebAppFactory _factory;

    public DbPmaEndpointsTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
    }

    private HttpClient AdminClient()
    {
        var client = _factory.CreateClient();
        client.DefaultRequestHeaders.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue(
            "Bearer", _factory.LoginAdminAsync().GetAwaiter().GetResult());
        return client;
    }

    [Fact]
    public async Task Post_WithoutToken_Returns401()
    {
        var client = _factory.CreateClient();
        var resp = await client.PostAsJsonAsync("/api/nodes/node-1/db/pma", new { op = "pma_status" });
        Assert.Equal(HttpStatusCode.Unauthorized, resp.StatusCode);
    }

    [Fact]
    public async Task AdminDeploy_DispatchesToBridge()
    {
        var client = AdminClient();
        // 节点不存在时下发桥报错（404/502 口径由桥决定），但不允许 403——Admin 有权。
        var resp = await client.PostAsJsonAsync("/api/nodes/no-such-node/db/pma",
            new { op = "pma_deploy", source = "/tmp/release", version = "5.2.1", timeoutMs = 5000 });
        Assert.NotEqual(HttpStatusCode.Forbidden, resp.StatusCode);
        Assert.NotEqual(HttpStatusCode.Unauthorized, resp.StatusCode);
    }
}
