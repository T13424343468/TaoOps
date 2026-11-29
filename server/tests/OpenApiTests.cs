using System.Security.Cryptography;
using Microsoft.AspNetCore.Http;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>断言清单正源：docs/design-v14/03-模块边界与接口契约.md（OpenApi 中间件：Token 校验、scope 判定、调用审计）。</summary>
public class OpenApiTokenStoreTests : IDisposable
{
    private readonly string _dir = Path.Combine(Path.GetTempPath(), "taoops-openapi-" + Guid.NewGuid().ToString("N"));

    private OpenApiTokenStore NewStore() => new(_dir);

    public void Dispose()
    {
        if (Directory.Exists(_dir)) Directory.Delete(_dir, recursive: true);
    }

    [Fact]
    public void Create_ReturnsPlaintextOnce_StoresSha256HashOnly()
    {
        var store = NewStore();
        var created = store.Create("ci-bot", "ro");
        // 明文格式与一次性：返回值是明文，账本里只有哈希。
        Assert.StartsWith("tao_", created.Token);
        Assert.NotEqual(created.Token, created.Record.TokenHash);
        // SHA-256 哈希正确性：与独立计算一致。
        var expected = Convert.ToHexString(SHA256.HashData(System.Text.Encoding.UTF8.GetBytes(created.Token))).ToLowerInvariant();
        Assert.Equal(expected, created.Record.TokenHash);
        // 列表不泄露明文与哈希。
        var listed = store.List().Single();
        Assert.Equal("ci-bot", listed.Name);
        Assert.DoesNotContain(created.Token, System.Text.Json.JsonSerializer.Serialize(store.List()));
    }

    [Fact]
    public void Validate_RoundTrip_And_TamperedToken()
    {
        var store = NewStore();
        var created = store.Create("bot", "rw");
        Assert.NotNull(store.Validate(created.Token));
        Assert.Null(store.Validate(created.Token + "x"));
        Assert.Null(store.Validate(""));
        Assert.Null(store.Validate(null));
    }

    [Fact]
    public void Revoke_Invalidates_Then_Idempotent()
    {
        var store = NewStore();
        var created = store.Create("bot", "ro");
        Assert.True(store.Revoke(created.Record.Id));
        Assert.Null(store.Validate(created.Token));
        // 重复撤销返回 false（已撤销/不存在均 false）。
        Assert.False(store.Revoke(created.Record.Id));
        Assert.False(store.Revoke("no-such-id"));
    }

    [Fact]
    public void Persistence_ReloadsHashesFromDisk()
    {
        var created = NewStore().Create("persist", "rw");
        // 新实例从同一 dataDir 重载，哈希校验依旧通过。
        var reloaded = NewStore();
        Assert.NotNull(reloaded.Validate(created.Token));
        Assert.Single(reloaded.List());
    }
}

public class OpenApiMiddlewareTests
{
    private readonly string _dir = Path.Combine(Path.GetTempPath(), "taoops-openapi-mw-" + Guid.NewGuid().ToString("N"));

    private static async Task<(bool NextCalled, DefaultHttpContext Ctx)> Invoke(
        OpenApiTokenStore store, TokenStore sessions, DefaultHttpContext ctx)
    {
        var nextCalled = false;
        var mw = new OpenApiMiddleware(_ =>
        {
            nextCalled = true;
            return Task.CompletedTask;
        });
        await mw.InvokeAsync(ctx, store, sessions);
        return (nextCalled, ctx);
    }

    private static DefaultHttpContext NewCtx(string method, string path, string? bearer = null)
    {
        var ctx = new DefaultHttpContext
        {
            Request = { Method = method, Path = path },
            Response = { Body = new MemoryStream() },
        };
        if (bearer is not null) ctx.Request.Headers.Authorization = $"Bearer {bearer}";
        return ctx;
    }

    [Fact]
    public async Task NoToken_Returns401()
    {
        var (next, ctx) = await Invoke(new OpenApiTokenStore(_dir), new TokenStore(),
            NewCtx("GET", "/api/openapi/tokens"));
        Assert.False(next);
        Assert.Equal(401, ctx.Response.StatusCode);
    }

    [Fact]
    public async Task BadToken_Returns401()
    {
        var (next, ctx) = await Invoke(new OpenApiTokenStore(_dir), new TokenStore(),
            NewCtx("GET", "/api/openapi/tokens", "tao_not-a-real-token"));
        Assert.False(next);
        Assert.Equal(401, ctx.Response.StatusCode);
    }

    [Fact]
    public async Task RoToken_Get_Passes()
    {
        var store = new OpenApiTokenStore(_dir);
        var created = store.Create("ro-bot", "ro");
        var (next, ctx) = await Invoke(store, new TokenStore(),
            NewCtx("GET", "/api/openapi/tokens", created.Token));
        Assert.True(next);
        Assert.Equal("openapi:ro-bot", ctx.Items["taoops.user"]);
        Assert.Equal("openapi:ro", ctx.Items["taoops.role"]);
    }

    [Fact]
    public async Task RoToken_OnWriteMethod_Returns403()
    {
        var store = new OpenApiTokenStore(_dir);
        var created = store.Create("ro-bot", "ro");
        var (next, ctx) = await Invoke(store, new TokenStore(),
            NewCtx("POST", "/api/openapi/tokens", created.Token));
        Assert.False(next);
        Assert.Equal(403, ctx.Response.StatusCode);
    }

    [Fact]
    public async Task RwToken_Write_Passes()
    {
        var store = new OpenApiTokenStore(_dir);
        var created = store.Create("rw-bot", "rw");
        var (next, ctx) = await Invoke(store, new TokenStore(),
            NewCtx("POST", "/api/openapi/tokens", created.Token));
        Assert.True(next);
        Assert.Equal("openapi:rw-bot", ctx.Items["taoops.user"]);
    }

    [Fact]
    public async Task RevokedToken_Returns401()
    {
        var store = new OpenApiTokenStore(_dir);
        var created = store.Create("doomed", "rw");
        store.Revoke(created.Record.Id);
        var (next, ctx) = await Invoke(store, new TokenStore(),
            NewCtx("GET", "/api/openapi/tokens", created.Token));
        Assert.False(next);
        Assert.Equal(401, ctx.Response.StatusCode);
    }

    [Fact]
    public async Task AdminSession_Passes_AsBootstrap()
    {
        var sessions = new TokenStore();
        var session = sessions.Issue("root", UserRole.Admin, DateTimeOffset.UtcNow.ToUnixTimeMilliseconds());
        var (next, ctx) = await Invoke(new OpenApiTokenStore(_dir), sessions,
            NewCtx("POST", "/api/openapi/tokens", session.Token));
        Assert.True(next);
        Assert.Equal("root", ctx.Items["taoops.user"]);
    }

    [Fact]
    public async Task NonAdminSession_Returns401()
    {
        var sessions = new TokenStore();
        var session = sessions.Issue("op1", UserRole.Operator, DateTimeOffset.UtcNow.ToUnixTimeMilliseconds());
        var (next, ctx) = await Invoke(new OpenApiTokenStore(_dir), sessions,
            NewCtx("GET", "/api/openapi/tokens", session.Token));
        Assert.False(next);
        Assert.Equal(401, ctx.Response.StatusCode);
    }

    [Fact]
    public async Task NonOpenApiPath_PassesThrough_Untouched()
    {
        // 非 /api/openapi/* 路径原样放行，交给既有 AuthMiddleware 处理。
        var (next, _) = await Invoke(new OpenApiTokenStore(_dir), new TokenStore(),
            NewCtx("GET", "/api/waf/rules"));
        Assert.True(next);
    }

    [Fact]
    public async Task RwToken_OnGet_Passes()
    {
        var store = new OpenApiTokenStore(_dir);
        var created = store.Create("rw-bot", "rw");
        var (next, _) = await Invoke(store, new TokenStore(),
            NewCtx("GET", "/api/openapi/tokens", created.Token));
        Assert.True(next);
    }
}

/// <summary>scope 策略矩阵（FR-B10-2）：ro 只读放行、写方法拒绝；rw 全放行；未知 scope 拒绝。</summary>
public class OpenApiPolicyTests
{
    [Theory]
    [InlineData("ro", "GET", true)]
    [InlineData("ro", "POST", false)]
    [InlineData("ro", "DELETE", false)]
    [InlineData("rw", "GET", true)]
    [InlineData("rw", "POST", true)]
    [InlineData("rw", "DELETE", true)]
    [InlineData("bogus", "GET", false)]
    [InlineData(null, "GET", false)]
    public void Allows_Matrix(string? scope, string method, bool expected) =>
        Assert.Equal(expected, OpenApiPolicy.Allows(scope, method));
}
