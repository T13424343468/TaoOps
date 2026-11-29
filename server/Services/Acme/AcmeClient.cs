using System.Formats.Asn1;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// ACME v2 客户端（FR-B6-1，中控侧纯实现，不依赖外部 certbot/ACME 库）：
/// directory → newNonce → newAccount → newOrder → authz/DNS-01 挑战 → poll →
/// finalize → 证书下载。JWS 用 ES256（P-256 账号密钥，.NET 内置 ECDsa），
/// 签名与 Thumbprint 自实现（口径同 S3SigV4 纯函数风格，零外部依赖）。
/// 测试环境指向 pebble（ACME 测试服务器），生产指向 Let's Encrypt directory。
/// </summary>
public sealed class AcmeClient
{
    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
        DefaultIgnoreCondition = System.Text.Json.Serialization.JsonIgnoreCondition.WhenWritingNull,
    };

    private readonly HttpClient _http;
    private readonly AcmeAccount _account;

    /// <summary>当前 directory 缓存（首次请求后填充）。</summary>
    private AcmeDirectory? _directory;

    /// <summary>构造：baseDirectory 为 ACME directory 地址；acceptUntrustedCerts 供 pebble 测试环境
    /// 信任自签端点证书（生产恒 false）。</summary>
    public AcmeClient(string baseDirectory, AcmeAccount account, bool acceptUntrustedCerts = false)
        : this(MakeHandler(acceptUntrustedCerts), baseDirectory, account) { }

    public AcmeClient(HttpMessageHandler handler, string baseDirectory, AcmeAccount account)
    {
        _http = new HttpClient(handler) { Timeout = TimeSpan.FromSeconds(60) };
        BaseDirectory = baseDirectory;
        _account = account;
    }

    public string BaseDirectory { get; }

    private static HttpClientHandler MakeHandler(bool acceptUntrusted)
    {
        var h = new HttpClientHandler();
        if (acceptUntrusted)
        {
            h.ServerCertificateCustomValidationCallback = (_, _, _, _) => true;
        }
        return h;
    }

    // ---- 协议步骤 ----

    /// <summary>拉取 directory（newNonce/newAccount/newOrder 等端点地址）。</summary>
    public async Task<AcmeDirectory> GetDirectoryAsync(CancellationToken ct = default)
    {
        if (_directory is not null) return _directory;
        using var resp = await _http.GetAsync(BaseDirectory, ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        var dir = JsonSerializer.Deserialize<AcmeDirectory>(
            await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false), JsonOpts)
            ?? throw new InvalidOperationException("ACME directory 响应为空。");
        if (string.IsNullOrEmpty(dir.NewNonce) || string.IsNullOrEmpty(dir.NewAccount) ||
            string.IsNullOrEmpty(dir.NewOrder))
            throw new InvalidOperationException("ACME directory 缺少必要端点地址。");
        _directory = dir;
        return dir;
    }

    /// <summary>注册账号（幂等）：首次带 JWK 返回 201，已有 key 返回 200，均取 Location 为 kid。</summary>
    public async Task<string> NewAccountAsync(string email, CancellationToken ct = default)
    {
        var dir = await GetDirectoryAsync(ct).ConfigureAwait(false);
        var payload = new Dictionary<string, object?>
        {
            ["termsOfServiceAgreed"] = true,
            ["contact"] = new[] { $"mailto:{email}" },
            ["onlyReturnExisting"] = false,
        };
        var (resp, _) = await SendJwsAsync<string>(dir.NewAccount, payload, withJwk: true, ct: ct).ConfigureAwait(false);
        var kid = resp.Headers.Location?.ToString()
            ?? throw new InvalidOperationException("newAccount 响应缺少 Location（kid）。");
        _account.SetKid(kid);
        return kid;
    }

    /// <summary>创建订单：返回订单地址与 finalize 地址（状态由后续 poll 驱动）。</summary>
    public async Task<AcmeOrderRef> NewOrderAsync(string domain, CancellationToken ct = default)
    {
        var dir = await GetDirectoryAsync(ct).ConfigureAwait(false);
        var payload = new
        {
            identifiers = new[] { new { type = "dns", value = domain } },
        };
        var (resp, _) = await SendJwsAsync<AcmeOrderBody>(dir.NewOrder, payload, ct: ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        var orderUrl = resp.Headers.Location?.ToString()
            ?? throw new InvalidOperationException("newOrder 响应缺少 Location。");
        var body = JsonSerializer.Deserialize<AcmeOrderBody>(
            await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false), JsonOpts)
            ?? throw new InvalidOperationException("newOrder 响应体为空。");
        return new AcmeOrderRef(orderUrl, body.Finalize ?? "", body.Authorizations ?? []);
    }

    /// <summary>查询订单（状态机 pending→ready→processing→valid/invalid）。</summary>
    public async Task<AcmeOrderBody> PollOrderAsync(string orderUrl, CancellationToken ct = default)
    {
        var (resp, body) = await SendJwsAsync<AcmeOrderBody>(orderUrl, null, postAsGet: true, ct: ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        return body;
    }

    public sealed record Authorization(string Url)
    {
        public string? Status { get; set; }
        public List<AcmeChallenge>? Challenges { get; set; }
    }

    public sealed class AcmeChallenge
    {
        public string Type { get; set; } = "";
        public string Url { get; set; } = "";
        public string Token { get; set; } = "";
        public string Status { get; set; } = "";
    }

    /// <summary>取授权对象（含 DNS-01 挑战 token）。</summary>
    public async Task<Authorization> GetAuthorizationAsync(string authzUrl, CancellationToken ct = default)
    {
        var (resp, body) = await SendJwsAsync<Authorization>(authzUrl, null, postAsGet: true, ct: ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        return body ?? throw new InvalidOperationException("authz 响应体为空。");
    }

    /// <summary>应答挑战（DNS-01：TXT 记录就绪后调用）。</summary>
    public async Task AnswerChallengeAsync(string challengeUrl, CancellationToken ct = default)
    {
        var (resp, _) = await SendJwsAsync<string>(challengeUrl, new { }, ct: ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
    }

    /// <summary>finalize：提交 CSR（DER base64url），订单进入 processing，轮询至 valid。</summary>
    public async Task<AcmeOrderBody> FinalizeAsync(string finalizeUrl, byte[] csrDer, CancellationToken ct = default)
    {
        var (resp, body) = await SendJwsAsync<AcmeOrderBody>(finalizeUrl, new { csr = B64Url(csrDer) }, ct: ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        return body;
    }

    /// <summary>下载证书（fullchain PEM）。</summary>
    public async Task<string> DownloadCertificateAsync(string certUrl, CancellationToken ct = default)
    {
        var (resp, body) = await SendJwsAsync<string>(certUrl, null, postAsGet: true, ct: ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        return body;
    }

    /// <summary>拉取 ACME 服务器根证书（pebble：GET /root），用于签发后验链。</summary>
    public async Task<string> GetRootCertificateAsync(string? rootUrl, CancellationToken ct = default)
    {
        if (string.IsNullOrEmpty(rootUrl)) return "";
        using var resp = await _http.GetAsync(rootUrl, ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        return await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
    }

    // ---- JWS 核心 ----

    /// <summary>发送 JWS 请求；badNonce 自动续 nonce 重试一次（RFC 8555 §6.4）。internal 供测试验证重试。</summary>
    internal async Task<(HttpResponseMessage Resp, TBody Body)> SendJwsAsync<TBody>(
        string url, object? payload, bool withJwk = false, bool postAsGet = false,
        CancellationToken ct = default)
    {
        var (resp, bodyText) = await SendJwsRawAsync(url, payload, withJwk, postAsGet, ct).ConfigureAwait(false);
        if (resp.IsSuccessStatusCode || !IsBadNonce(bodyText))
        {
            return (resp, DeserializeBody<TBody>(bodyText)!);
        }
        // badNonce：换 nonce 重试一次。
        (resp, bodyText) = await SendJwsRawAsync(url, payload, withJwk, postAsGet, ct).ConfigureAwait(false);
        return (resp, DeserializeBody<TBody>(bodyText)!);
    }

    private static TBody? DeserializeBody<TBody>(string bodyText)
    {
        if (typeof(TBody) == typeof(string)) return (TBody)(object)bodyText;
        if (string.IsNullOrWhiteSpace(bodyText)) return default;
        return JsonSerializer.Deserialize<TBody>(bodyText, JsonOpts);
    }

    private async Task<(HttpResponseMessage, string)> SendJwsRawAsync(
        string url, object? payload, bool withJwk, bool postAsGet, CancellationToken ct)
    {
        var dir = await GetDirectoryAsync(ct).ConfigureAwait(false);
        var nonce = await FetchNonceAsync(dir, ct).ConfigureAwait(false);

        var header = new Dictionary<string, object?>
        {
            ["alg"] = "ES256",
            ["nonce"] = nonce,
            ["url"] = url,
        };
        if (withJwk) header["jwk"] = _account.PublicJwk();
        else header["kid"] = _account.Kid ?? throw new InvalidOperationException("账号 kid 未初始化，先调 NewAccountAsync。");

        var protectedB64 = B64Url(JsonSerializer.SerializeToUtf8Bytes(header, JsonOpts));
        var payloadB64 = postAsGet ? "" : B64Url(
            payload is null ? Array.Empty<byte>() : JsonSerializer.SerializeToUtf8Bytes(payload, payload.GetType(), JsonOpts));
        var signingInput = Encoding.ASCII.GetBytes($"{protectedB64}.{payloadB64}");
        var sig = _account.Sign(signingInput);

        var jws = new Dictionary<string, object?>
        {
            ["protected"] = protectedB64,
            ["payload"] = payloadB64,
            ["signature"] = sig,
        };
        using var content = new ByteArrayContent(JsonSerializer.SerializeToUtf8Bytes(jws, JsonOpts));
        content.Headers.ContentType = new System.Net.Http.Headers.MediaTypeHeaderValue("application/jose+json");
        using var req = new HttpRequestMessage(HttpMethod.Post, url) { Content = content };
        var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
        var bodyText = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
        return (resp, bodyText);
    }

    private async Task<string> FetchNonceAsync(AcmeDirectory dir, CancellationToken ct)
    {
        using var req = new HttpRequestMessage(HttpMethod.Head, dir.NewNonce);
        using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
        resp.EnsureSuccessStatusCode();
        if (!resp.Headers.TryGetValues("Replay-Nonce", out var values))
            throw new InvalidOperationException("newNonce 响应缺少 Replay-Nonce。");
        return values.First();
    }

    private static bool IsBadNonce(string body) =>
        body.Contains("urn:ietf:params:acme:error:badNonce", StringComparison.Ordinal);

    // ---- 纯函数工具（单测覆盖向量） ----

    /// <summary>base64url（无填充，RFC 4648 §5）。</summary>
    public static string B64Url(byte[] data) =>
        Convert.ToBase64String(data).TrimEnd('=').Replace('+', '-').Replace('/', '_');

    /// <summary>DNS-01 记录值：base64url(SHA256(keyAuthorization))，keyAuthorization = token + "." + thumbprint。</summary>
    public static string Dns01RecordValue(string token, string thumbprint)
    {
        using var sha = SHA256.Create();
        var digest = sha.ComputeHash(Encoding.ASCII.GetBytes($"{token}.{thumbprint}"));
        return B64Url(digest);
    }

    /// <summary>DNS-01 记录名：_acme-challenge.&lt;domain&gt;。</summary>
    public static string Dns01RecordName(string domain) => $"_acme-challenge.{domain}";
}

/// <summary>ACME directory 端点地址（snake_case 对齐 RFC 8555 元数据文档）。</summary>
public sealed class AcmeDirectory
{
    public string NewNonce { get; set; } = "";
    public string NewAccount { get; set; } = "";
    public string NewOrder { get; set; } = "";
    public string RevokeCert { get; set; } = "";
    public string KeyChange { get; set; } = "";
}

/// <summary>订单响应体（状态/finalize/authorizations/certificate）。</summary>
public sealed class AcmeOrderBody
{
    public string Status { get; set; } = "";
    public string? Finalize { get; set; }
    public List<string>? Authorizations { get; set; }
    public string? Certificate { get; set; }
}

/// <summary>newOrder 返回引用：订单地址 + finalize 地址 + 授权地址列表。</summary>
public sealed record AcmeOrderRef(string OrderUrl, string FinalizeUrl, IReadOnlyList<string> AuthorizationUrls);
