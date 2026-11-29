using System.Security.Cryptography;
using System.Text.Json;
using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>开放 API token scope（FR-B10-2）：只读 ro / 读写 rw 两级。</summary>
public enum OpenApiScope
{
    Ro,
    Rw,
}

/// <summary>开放 API token 落盘记录：仅存 SHA-256 哈希，明文只在创建时返回一次。</summary>
public sealed class OpenApiToken
{
    public string Id { get; set; } = "";
    public string Name { get; set; } = "";
    public string TokenHash { get; set; } = "";
    public string Scope { get; set; } = "ro";
    public long CreatedMs { get; set; }
    public long RevokedMs { get; set; }
}

/// <summary>开放 API token 创建结果：明文 token 只在此处出现一次。</summary>
public sealed record OpenApiTokenCreated(OpenApiToken Record, string Token);

/// <summary>
/// 开放 API token 账本（FR-B10-2）：CSPRNG 明文 → SHA-256 哈希落盘
/// （dataDir/openapi/tokens.json），校验走哈希比对，撤销后即刻失效。
/// </summary>
public sealed class OpenApiTokenStore
{
    private static readonly JsonSerializerOptions JsonOpts = new();
    private readonly string _filePath;
    private readonly object _lock = new();
    private List<OpenApiToken> _tokens = [];

    public OpenApiTokenStore(string dataDir)
    {
        var dir = Path.Combine(dataDir, "openapi");
        Directory.CreateDirectory(dir);
        _filePath = Path.Combine(dir, "tokens.json");
        if (File.Exists(_filePath))
        {
            try
            {
                _tokens = JsonSerializer.Deserialize<List<OpenApiToken>>(File.ReadAllText(_filePath), JsonOpts) ?? [];
            }
            catch (JsonException) { _tokens = []; }
        }
    }

    /// <summary>签发新 token：明文仅随返回值出现一次，落盘只有哈希。</summary>
    public OpenApiTokenCreated Create(string name, string scope)
    {
        var token = "tao_" + Convert.ToBase64String(RandomNumberGenerator.GetBytes(32))
            .TrimEnd('=').Replace('+', '-').Replace('/', '_');
        var record = new OpenApiToken
        {
            Id = Guid.NewGuid().ToString("N"),
            Name = name,
            TokenHash = Hash(token),
            Scope = scope,
            CreatedMs = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds(),
        };
        lock (_lock)
        {
            _tokens.Add(record);
            Save();
        }
        return new OpenApiTokenCreated(record, token);
    }

    public IReadOnlyList<OpenApiToken> List()
    {
        lock (_lock) return _tokens.ToList();
    }

    /// <summary>校验明文 token：哈希命中且未撤销返回记录，否则 null。</summary>
    public OpenApiToken? Validate(string? token)
    {
        if (string.IsNullOrEmpty(token)) return null;
        var hash = Hash(token);
        lock (_lock)
        {
            return _tokens.FirstOrDefault(t => t.TokenHash == hash && t.RevokedMs == 0);
        }
    }

    /// <summary>按 id 撤销；已撤销或不存在返回 false。</summary>
    public bool Revoke(string id)
    {
        lock (_lock)
        {
            var token = _tokens.FirstOrDefault(t => t.Id == id);
            if (token is null || token.RevokedMs != 0) return false;
            token.RevokedMs = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();
            Save();
            return true;
        }
    }

    private void Save() =>
        File.WriteAllText(_filePath, JsonSerializer.Serialize(_tokens, JsonOpts));

    internal static string Hash(string token) =>
        Convert.ToHexString(SHA256.HashData(System.Text.Encoding.UTF8.GetBytes(token))).ToLowerInvariant();
}

/// <summary>
/// 开放 API scope 策略（FR-B10-2）：ro 只放行读方法，rw 全放行。
/// 单一正源，中间件与矩阵测试共用；未知 scope 默认拒绝。
/// </summary>
public static class OpenApiPolicy
{
    private static readonly string[] WriteMethods = ["POST", "PUT", "DELETE", "PATCH"];

    /// <summary>scope 是否放行该请求方法；未知 scope 拒绝。</summary>
    public static bool Allows(string? scope, string method) => scope switch
    {
        "rw" => true,
        "ro" => !WriteMethods.Contains(method.ToUpperInvariant()),
        _ => false,
    };
}

/// <summary>
/// 开放 API 鉴权中间件（FR-B10-2）：仅接管 /api/openapi/* 前缀（其余路径原样放行，
/// 交给既有 AuthMiddleware）。校验次序：API token（哈希比对）→ Admin 会话（管理面引导）。
/// 无 token/无效 token/已撤销 → 401；ro token 打写方法 → 403。
/// 身份写入 taoops.user/role 供外层审计中间件留痕。
/// </summary>
public sealed class OpenApiMiddleware
{
    private readonly RequestDelegate _next;

    public OpenApiMiddleware(RequestDelegate next) => _next = next;

    public async Task InvokeAsync(HttpContext ctx, OpenApiTokenStore store, TokenStore sessions)
    {
        var path = ctx.Request.Path.Value ?? "";
        if (!path.StartsWith("/api/openapi/", StringComparison.Ordinal))
        {
            await _next(ctx);
            return;
        }

        var raw = ctx.Request.Headers.Authorization.ToString();
        var token = raw.StartsWith("Bearer ", StringComparison.Ordinal) ? raw["Bearer ".Length..].Trim() : raw;

        var apiToken = store.Validate(token);
        if (apiToken is not null)
        {
            if (!OpenApiPolicy.Allows(apiToken.Scope, ctx.Request.Method))
            {
                ctx.Response.StatusCode = 403;
                await ctx.Response.WriteAsJsonAsync(new { error = "read-only scope" });
                return;
            }
            ctx.Items["taoops.user"] = $"openapi:{apiToken.Name}";
            ctx.Items["taoops.role"] = $"openapi:{apiToken.Scope}";
            await _next(ctx);
            return;
        }

        // 管理面引导：Admin 会话可管理 token（首个 token 由界面签发，避免鸡生蛋）。
        var now = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();
        var session = sessions.Validate(token, now);
        if (session is not null && session.Role == UserRole.Admin)
        {
            ctx.Items["taoops.user"] = session.Username;
            ctx.Items["taoops.role"] = session.Role.ToString();
            await _next(ctx);
            return;
        }

        ctx.Response.StatusCode = 401;
        await ctx.Response.WriteAsJsonAsync(new { error = "authentication required" });
    }
}
