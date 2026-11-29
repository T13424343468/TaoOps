using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>主题端点（FR-B10-3）：角色矩阵、校验、回显、审计、落盘持久。</summary>
[Collection("Integration")]
public class ThemeEndpointsTests
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public ThemeEndpointsTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
    }

    private async Task AsAdmin() =>
        _client.DefaultRequestHeaders.Authorization = new("Bearer", await _factory.LoginAdminAsync());

    private async Task<string> CreateUserWithPassword(string role, string username, string password)
    {
        await AsAdmin();
        var res = await _client.PostAsJsonAsync("/api/auth/users", new { username, password, role });
        Assert.True(res.IsSuccessStatusCode, $"create user failed: {res.StatusCode}");
        return username;
    }

    private async Task<string> LoginAs(string username, string password)
    {
        using var c = _factory.CreateClient();
        var res = await c.PostAsJsonAsync("/api/auth/login", new { username, password });
        res.EnsureSuccessStatusCode();
        return (await res.Content.ReadFromJsonAsync<JsonElement>()).GetProperty("token").GetString()!;
    }

    private static string Rnd(string prefix) => $"{prefix}-{Guid.NewGuid():N}".ToLowerInvariant()[..24];

    [Fact]
    public async Task Themes_RoleValidationEchoAndAudit()
    {
        // 未登录 → 401。
        using var anon = _factory.CreateClient();
        Assert.Equal(HttpStatusCode.Unauthorized,
            (await anon.PutAsJsonAsync("/api/themes", new { themeColor = "#00b96b", darkMode = false })).StatusCode);

        // Operator → 403。
        var opUser = Rnd("thop");
        var opPass = "p4ssw0rd-thop";
        await CreateUserWithPassword("Operator", opUser, opPass);
        using var opClient = _factory.CreateClient();
        opClient.DefaultRequestHeaders.Authorization = new("Bearer", await LoginAs(opUser, opPass));
        Assert.Equal(HttpStatusCode.Forbidden,
            (await opClient.PutAsJsonAsync("/api/themes", new { themeColor = "#00b96b", darkMode = false })).StatusCode);

        await AsAdmin();

        // 非法主题色 → 400（缺 #、位数不足、非十六进制）。
        Assert.Equal(HttpStatusCode.BadRequest,
            (await _client.PutAsJsonAsync("/api/themes", new { themeColor = "00b96b", darkMode = false })).StatusCode);
        Assert.Equal(HttpStatusCode.BadRequest,
            (await _client.PutAsJsonAsync("/api/themes", new { themeColor = "#00b96", darkMode = false })).StatusCode);
        Assert.Equal(HttpStatusCode.BadRequest,
            (await _client.PutAsJsonAsync("/api/themes", new { themeColor = "#00b96g", darkMode = false })).StatusCode);

        // 合法值 → 200，GET 回显一致，审计留痕。
        var ok = await _client.PutAsJsonAsync("/api/themes", new { themeColor = "#00b96b", darkMode = false });
        Assert.True(ok.IsSuccessStatusCode, $"valid put failed: {ok.StatusCode} {await ok.Content.ReadAsStringAsync()}");
        var body = await ok.Content.ReadFromJsonAsync<JsonElement>();
        Assert.Equal("#00b96b", body.GetProperty("theme_color").GetString());
        Assert.False(body.GetProperty("dark_mode").GetBoolean());

        var echo = await _client.GetFromJsonAsync<JsonElement>("/api/themes");
        Assert.Equal("#00b96b", echo.GetProperty("theme_color").GetString());
        Assert.False(echo.GetProperty("dark_mode").GetBoolean());

        // 审计留痕（settings.theme）。
        var audit = await _client.GetAsync("/api/audit");
        Assert.Contains("settings.theme", await audit.Content.ReadAsStringAsync());

        // 大写十六进制合法（口径：#rrggbb 六位十六进制，大小写均可）。
        Assert.True((await _client.PutAsJsonAsync("/api/themes", new { themeColor = "#FF00AA", darkMode = true }))
            .IsSuccessStatusCode);
    }
}
