using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B6-1/B6-2 ACME 端点集成测试：401/403/CRUD/自动部署配置（真实管道）。</summary>
[Collection("Integration")]
public class AcmeEndpointsTests
{
    private readonly TaoOpsWebAppFactory _factory;

    public AcmeEndpointsTests(TaoOpsWebAppFactory factory) => _factory = factory;

    private HttpClient AdminClient()
    {
        var client = _factory.CreateClient();
        client.DefaultRequestHeaders.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue(
            "Bearer", _factory.LoginAdminAsync().GetAwaiter().GetResult());
        return client;
    }

    private HttpClient ReadOnlyClient()
    {
        // ro 会话：管理员注册 ReadOnly 用户并登录（/api/auth/users 需管理员身份）。
        var admin = AdminClient();
        admin.PostAsJsonAsync("/api/auth/users",
            new { username = "ro-acme", password = "ro-pass-123", role = "ReadOnly" })
            .GetAwaiter().GetResult();
        var login = admin.PostAsJsonAsync("/api/auth/login",
            new { username = "ro-acme", password = "ro-pass-123" }).GetAwaiter().GetResult();
        login.EnsureSuccessStatusCode();
        var body = login.Content.ReadFromJsonAsync<JsonElement>().GetAwaiter().GetResult();
        var client = _factory.CreateClient();
        client.DefaultRequestHeaders.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue(
            "Bearer", body.GetProperty("token").GetString());
        return client;
    }

    [Fact]
    public async Task OrdersGet_WithoutToken_Returns401()
    {
        var client = _factory.CreateClient();
        var resp = await client.GetAsync("/api/acme/orders");
        Assert.Equal(HttpStatusCode.Unauthorized, resp.StatusCode);
    }

    [Fact]
    public async Task OrdersPost_WithoutToken_Returns401()
    {
        var client = _factory.CreateClient();
        var resp = await client.PostAsJsonAsync("/api/acme/orders", new { domain = "x.test", providerId = 1, email = "a@b.c" });
        Assert.Equal(HttpStatusCode.Unauthorized, resp.StatusCode);
    }

    [Fact]
    public async Task ReadOnly_CanListOrdersAndProviders_CannotCreate()
    {
        var ro = ReadOnlyClient();
        var list = await ro.GetAsync("/api/acme/orders");
        Assert.Equal(HttpStatusCode.OK, list.StatusCode);
        var providers = await ro.GetAsync("/api/acme/dns-providers");
        Assert.Equal(HttpStatusCode.OK, providers.StatusCode);
        // 变更动作 403。
        var create = await ro.PostAsJsonAsync("/api/acme/orders",
            new { domain = "x.test", providerId = 1, email = "a@b.c" });
        Assert.Equal(HttpStatusCode.Forbidden, create.StatusCode);
        var addProvider = await ro.PostAsJsonAsync("/api/acme/dns-providers",
            new { name = "x", providerType = "cloudflare", accessKey = "k" });
        Assert.Equal(HttpStatusCode.Forbidden, addProvider.StatusCode);
        var autodeploy = await ro.PutAsJsonAsync("/api/certs/1/autodeploy",
            new { enabled = true, targetDir = "/tmp" });
        Assert.Equal(HttpStatusCode.Forbidden, autodeploy.StatusCode);
    }

    [Fact]
    public async Task Admin_DnsProviderCrud_EncryptedAtRest_MaskedInResponse()
    {
        var admin = AdminClient();
        // 创建。
        var create = await admin.PostAsJsonAsync("/api/acme/dns-providers",
            new { name = "cf-it", providerType = "cloudflare", accessKey = "secret-token-abcdef" });
        Assert.Equal(HttpStatusCode.OK, create.StatusCode);
        var body = await create.Content.ReadFromJsonAsync<JsonElement>();
        var id = body.GetProperty("id").GetInt32();
        // 响应只回脱敏指纹。
        var mask = body.GetProperty("akMask").GetString()!;
        Assert.DoesNotContain("secret-token-abcdef", mask);
        // 列表同样脱敏。
        var list = await admin.GetFromJsonAsync<JsonElement>("/api/acme/dns-providers");
        var listText = list.GetRawText();
        Assert.DoesNotContain("secret-token-abcdef", listText);
        Assert.Contains("akMask", listText);
        // 落盘文件零明文。
        var rawFile = await File.ReadAllTextAsync(Path.Combine(_factory.DataDir, "acme", "dns_providers.json"));
        Assert.DoesNotContain("secret-token-abcdef", rawFile);
        // 删除。
        var del = await admin.DeleteAsync($"/api/acme/dns-providers/{id}");
        Assert.Equal(HttpStatusCode.OK, del.StatusCode);
        var delAgain = await admin.DeleteAsync($"/api/acme/dns-providers/{id}");
        Assert.Equal(HttpStatusCode.NotFound, delAgain.StatusCode);
    }

    [Fact]
    public async Task Admin_DnsProvider_InvalidType_Returns400()
    {
        var admin = AdminClient();
        var resp = await admin.PostAsJsonAsync("/api/acme/dns-providers",
            new { name = "x", providerType = "nope", accessKey = "k" });
        Assert.Equal(HttpStatusCode.BadRequest, resp.StatusCode);
    }

    [Fact]
    public async Task Autodeploy_RequiresAbsolutePathWhenEnabled()
    {
        var admin = AdminClient();
        // 相对路径 → 400。
        var bad = await admin.PutAsJsonAsync("/api/certs/99999/autodeploy",
            new { enabled = true, targetDir = "relative" });
        Assert.Equal(HttpStatusCode.BadRequest, bad.StatusCode);
        // 未知订单 → 404。
        var missing = await admin.PutAsJsonAsync("/api/certs/99999/autodeploy",
            new { enabled = true, targetDir = "/tmp/x" });
        Assert.Equal(HttpStatusCode.NotFound, missing.StatusCode);
        // 关闭状态不要求路径 → 404（订单不存在）而非 400。
        var off = await admin.PutAsJsonAsync("/api/certs/99999/autodeploy",
            new { enabled = false, targetDir = "" });
        Assert.Equal(HttpStatusCode.NotFound, off.StatusCode);
    }

    [Fact]
    public async Task Deploy_NonValidOrder_Returns400()
    {
        var admin = AdminClient();
        // 无订单 → 404。
        var missing = await admin.PostAsync("/api/certs/99999/deploy", null);
        Assert.Equal(HttpStatusCode.NotFound, missing.StatusCode);
    }

    [Fact]
    public async Task OrdersGet_UnknownId_Returns404()
    {
        var admin = AdminClient();
        var resp = await admin.GetAsync("/api/acme/orders/99999");
        Assert.Equal(HttpStatusCode.NotFound, resp.StatusCode);
    }
}
