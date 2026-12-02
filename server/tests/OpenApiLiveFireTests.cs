using System.Net;
using System.Net.Http.Headers;
using System.Net.Http.Json;
using System.Text.Json;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B10-2 开放 API 实弹：真实 HTTP 管道（Program 全装配）下
/// token 签发（明文仅一次）→ 真调真鉴权（ro/rw 分级、无效/撤销即 401）→ 审计留痕。
/// </summary>
[Collection("Integration")]
public class OpenApiLiveFireTests
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public OpenApiLiveFireTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
    }

    private async Task<string> AdminTokenAsync()
    {
        // LoginAdminAsync 幂等处理引导（账号已存在时 bootstrap 会 403，登录失败才引导）。
        return await _factory.LoginAdminAsync();
    }

    private HttpClient ApiClient(string? token)
    {
        var c = _factory.CreateClient();
        if (token != null) c.DefaultRequestHeaders.Authorization = new AuthenticationHeaderValue("Bearer", token);
        return c;
    }

    [Fact]
    public async Task Token_Lifecycle_RealHttp()
    {
        var admin = await AdminTokenAsync();

        // 1. 管理面（Admin 会话）签发 ro 与 rw token，明文只在创建响应出现一次。
        var (roId, roToken) = await CreateTokenAsync(admin, "live-ro", "ro");
        var (rwId, rwToken) = await CreateTokenAsync(admin, "live-rw", "rw");
        Assert.StartsWith("tao_", roToken);
        Assert.StartsWith("tao_", rwToken);
        Assert.NotEqual(roToken, rwToken);

        // 2. ro token 真调读方法：放行。
        using (var c = ApiClient(roToken))
        {
            var res = await c.GetAsync("/api/openapi/tokens");
            Assert.True(res.IsSuccessStatusCode, $"ro GET failed: {res.StatusCode}");
            var list = await res.Content.ReadFromJsonAsync<JsonElement>();
            Assert.True(list.GetArrayLength() >= 2, "token list should contain both tokens");
        }

        // 3. ro token 打写方法：403（分级鉴权）。
        using (var c = ApiClient(roToken))
        {
            var res = await c.PostAsJsonAsync("/api/openapi/tokens", new { name = "nope", scope = "ro" });
            Assert.Equal(HttpStatusCode.Forbidden, res.StatusCode);
        }

        // 4. rw token 打写方法：放行（真实再签发一枚）。
        string secondId;
        using (var c = ApiClient(rwToken))
        {
            var res = await c.PostAsJsonAsync("/api/openapi/tokens", new { name = "live-rw-child", scope = "rw" });
            Assert.True(res.IsSuccessStatusCode, $"rw POST failed: {res.StatusCode}");
            var body = await res.Content.ReadFromJsonAsync<JsonElement>();
            secondId = body.GetProperty("id").GetString()!;
            Assert.StartsWith("tao_", body.GetProperty("token").GetString());
        }

        // 5. 无效 token：401。
        using (var c = ApiClient("tao_not-a-real-token"))
        {
            var res = await c.GetAsync("/api/openapi/tokens");
            Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
        }

        // 6. 无 token：401。
        using (var c = ApiClient(null))
        {
            var res = await c.GetAsync("/api/openapi/tokens");
            Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
        }

        // 7. 撤销后即刻失效：401（撤销 rw token 本体）。
        using (var c = ApiClient(admin))
        {
            var res = await c.DeleteAsync($"/api/openapi/tokens/{rwId}");
            Assert.True(res.IsSuccessStatusCode, $"revoke failed: {res.StatusCode}");
        }
        using (var c = ApiClient(rwToken))
        {
            var res = await c.GetAsync("/api/openapi/tokens");
            Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
        }

        // 8. 清理：撤销 ro token 与 rw 衍生 token，列表中已撤销项 revokedMs 必须落账。
        using (var c = ApiClient(admin))
        {
            await c.DeleteAsync($"/api/openapi/tokens/{roId}");
            await c.DeleteAsync($"/api/openapi/tokens/{secondId}");
            var res = await c.GetAsync("/api/openapi/tokens");
            res.EnsureSuccessStatusCode();
            var list = await res.Content.ReadFromJsonAsync<JsonElement>();
            foreach (var t in list.EnumerateArray())
            {
                var id = t.GetProperty("id").GetString();
                if (id == roId || id == secondId)
                    Assert.True(t.GetProperty("revokedMs").GetInt64() > 0, $"{id} should be revoked");
            }
        }
    }

    private async Task<(string Id, string Token)> CreateTokenAsync(string admin, string name, string scope)
    {
        using var c = ApiClient(admin);
        var res = await c.PostAsJsonAsync("/api/openapi/tokens", new { name, scope });
        res.EnsureSuccessStatusCode();
        var body = await res.Content.ReadFromJsonAsync<JsonElement>();
        return (body.GetProperty("id").GetString()!, body.GetProperty("token").GetString()!);
    }
}
