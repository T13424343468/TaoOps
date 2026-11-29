using System.Net;
using System.Net.Http.Json;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B11-1 邮局端点集成测试：401/403/派发口径。</summary>
[Collection("Integration")]
public class MailEndpointsTests
{
    private readonly TaoOpsWebAppFactory _factory;

    public MailEndpointsTests(TaoOpsWebAppFactory factory)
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
        var resp = await client.PostAsJsonAsync("/api/nodes/node-1/mail", new { op = "status" });
        Assert.Equal(HttpStatusCode.Unauthorized, resp.StatusCode);
    }

    [Fact]
    public async Task AdminSetup_DispatchesToBridge()
    {
        var client = AdminClient();
        // 节点不存在时下发桥报错（404/502 口径由桥决定），但不允许 403——Admin 有权。
        var resp = await client.PostAsJsonAsync("/api/nodes/no-such-node/mail",
            new { op = "setup", domain = "example.test", timeoutMs = 5000 });
        Assert.NotEqual(HttpStatusCode.Forbidden, resp.StatusCode);
        Assert.NotEqual(HttpStatusCode.Unauthorized, resp.StatusCode);
    }
}
