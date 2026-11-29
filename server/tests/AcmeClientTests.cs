using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using TaoOps.Server.Services.Acme;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B6-1 AcmeClient 纯函数与协议解析单测：base64url、Thumbprint、DNS-01 记录值、
/// DER→P1363 签名转换、directory 解析、badNonce 重试。</summary>
public class AcmeClientTests
{
    [Fact]
    public void B64Url_NoPadding_UrlSafe()
    {
        // RFC 4648 §5 向量：+ → -，/ → _，去填充（0x7C3F→"fD8"，0x6BE6FF→"a-b_8"→去尾填充位）。
        Assert.Equal("", AcmeClient.B64Url(Array.Empty<byte>()));
        Assert.Equal("fD8", AcmeClient.B64Url(Convert.FromHexString("7C3F")));
        Assert.Equal("a-b_", AcmeClient.B64Url(new byte[] { 0x6b, 0xe6, 0xff }));
        Assert.DoesNotContain("+", AcmeClient.B64Url(new byte[] { 0xfb, 0xff, 0xbf })); // "+/+/" → "-_-_"
        Assert.Equal("-_-_", AcmeClient.B64Url(new byte[] { 0xfb, 0xff, 0xbf }));
        Assert.DoesNotContain("=", AcmeClient.B64Url(new byte[] { 0x01, 0x02, 0x03 }));
    }

    [Fact]
    public void Dns01RecordValue_MatchesRfc8555Appendix()
    {
        // DNS-01：base64url(SHA256(keyAuthorization))；keyAuthorization = token.thumbprint。
        var token = "test-token";
        var thumb = "test-thumbprint";
        var expected = AcmeClient.B64Url(
            SHA256.HashData(Encoding.ASCII.GetBytes($"{token}.{thumb}")));
        Assert.Equal(expected, AcmeClient.Dns01RecordValue(token, thumb));
        // 确定性：同输入同输出。
        Assert.Equal(AcmeClient.Dns01RecordValue(token, thumb), AcmeClient.Dns01RecordValue(token, thumb));
        // 43 字符（256 位 base64url 无填充）。
        Assert.Equal(43, AcmeClient.Dns01RecordValue(token, thumb).Length);
    }

    [Fact]
    public void Dns01RecordName_PrefixAcmeChallenge() =>
        Assert.Equal("_acme-challenge.www.example.com", AcmeClient.Dns01RecordName("www.example.com"));

    [Fact]
    public void Thumbprint_MatchesRfc7638CanonicalJson()
    {
        // Thumbprint = SHA256(规范化 JWK JSON) 的 base64url；手工构造同口径期望值。
        using var key = ECDsa.Create(ECCurve.NamedCurves.nistP256);
        var account = new AcmeAccount(key);
        var p = key.ExportParameters(false);
        var canonical = JsonSerializer.Serialize(new Dictionary<string, string>
        {
            ["crv"] = "P-256",
            ["kty"] = "EC",
            ["x"] = AcmeClient.B64Url(p.Q.X!),
            ["y"] = AcmeClient.B64Url(p.Q.Y!),
        });
        var expected = AcmeClient.B64Url(SHA256.HashData(Encoding.UTF8.GetBytes(canonical)));
        Assert.Equal(expected, account.Thumbprint());
        // 确定性。
        Assert.Equal(account.Thumbprint(), account.Thumbprint());
    }

    [Fact]
    public void Sign_VerifiableWithPublicKey()
    {
        // ES256 签名可被公钥验证（SignData 同口径），且 P1363 定长 64 字节解码。
        var account = AcmeAccount.Generate();
        var sig = account.Sign(Encoding.UTF8.GetBytes("signing-input"));
        var raw = Convert.FromBase64String(sig.Replace('-', '+').Replace('_', '/').PadRight((sig.Length + 3) / 4 * 4, '='));
        Assert.Equal(64, raw.Length); // r||s 各 32 字节
        // 用公钥重建 ECDsa 验证（P1363 定长格式）。
        var jwk = account.PublicJwk();
        var pub = ECDsa.Create(new ECParameters
        {
            Curve = ECCurve.NamedCurves.nistP256,
            Q = new ECPoint
            {
                X = Convert.FromBase64String(jwk["x"].Replace('-', '+').Replace('_', '/').PadRight((jwk["x"].Length + 3) / 4 * 4, '=')),
                Y = Convert.FromBase64String(jwk["y"].Replace('-', '+').Replace('_', '/').PadRight((jwk["y"].Length + 3) / 4 * 4, '=')),
            },
        });
        Assert.True(pub.VerifyData(Encoding.UTF8.GetBytes("signing-input"), raw, HashAlgorithmName.SHA256, DSASignatureFormat.IeeeP1363FixedFieldConcatenation));
        Assert.False(pub.VerifyData(Encoding.UTF8.GetBytes("tampered"), raw, HashAlgorithmName.SHA256, DSASignatureFormat.IeeeP1363FixedFieldConcatenation));
    }

    [Fact]
    public void DerToP1363_HandlesLeadingZeroPadding()
    {
        // DER SEQUENCE{INTEGER r, INTEGER s}：r/s 高位为 0 时被省略，P1363 需零填充回 32 字节。
        // r=1 编码 02 01 01；s=0x010203 编码 02 03 01 02 03；内容 8 字节，总长 2+8=10。
        byte[] der = { 0x30, 0x08, 0x02, 0x01, 0x01, 0x02, 0x03, 0x01, 0x02, 0x03 }; // r=1, s=0x010203
        var p1363 = AcmeAccount.DerToP1363(der);
        Assert.Equal(64, p1363.Length);
        Assert.Equal(0, p1363[0]);
        Assert.Equal(1, p1363[31]);
        Assert.Equal(0, p1363[32]);
        Assert.Equal(0, p1363[33]);
        Assert.Equal(1, p1363[61]);
        Assert.Equal(2, p1363[62]);
        Assert.Equal(3, p1363[63]);
    }

    [Fact]
    public void AccountKey_PemRoundTrip()
    {
        var original = AcmeAccount.Generate();
        var restored = AcmeAccount.FromPem(original.ExportPem());
        Assert.Equal(original.Thumbprint(), restored.Thumbprint());
        Assert.Equal(original.PublicJwk()["x"], restored.PublicJwk()["x"]);
        Assert.Equal(original.PublicJwk()["y"], restored.PublicJwk()["y"]);
    }

    [Fact]
    public async Task Directory_ParsesEndpoints()
    {
        // 桩 directory：字段 snake_case（RFC 8555 元数据文档口径）。
        var handler = new StubHandler("""{"newNonce":"https://a/n","newAccount":"https://a/acct","newOrder":"https://a/order"}""");
        var client = new AcmeClient(handler, "https://a/dir", AcmeAccount.Generate());
        var dir = await client.GetDirectoryAsync();
        Assert.Equal("https://a/n", dir.NewNonce);
        Assert.Equal("https://a/acct", dir.NewAccount);
        Assert.Equal("https://a/order", dir.NewOrder);
        // 缓存：第二次不再发请求（handler 计数不变）。
        await client.GetDirectoryAsync();
        Assert.Single(handler.Requests);
    }

    [Fact]
    public async Task Directory_MissingEndpoints_Throws()
    {
        var handler = new StubHandler("""{"newNonce":"https://a/n"}""");
        var client = new AcmeClient(handler, "https://a/dir", AcmeAccount.Generate());
        await Assert.ThrowsAsync<InvalidOperationException>(() => client.GetDirectoryAsync());
    }

    [Fact]
    public async Task NewAccount_UsesJwkAndReadsKid()
    {
        // 桩同时应答 directory（首个 GET）与 newAccount（首个 POST）。
        var handler = new StubHandler("""{"newNonce":"https://a/n","newAccount":"https://a/acct","newOrder":"https://a/order"}""",
            headers: new Dictionary<string, string> { ["Location"] = "https://a/acct/1" });
        var client = new AcmeClient(handler, "https://a/dir", AcmeAccount.Generate());
        var kid = await client.NewAccountAsync("admin@example.test");
        Assert.Equal("https://a/acct/1", kid);
        // 请求序列：0=GET directory，1=HEAD newNonce，2=POST newAccount。
        Assert.Equal(3, handler.Requests.Count);
        // JWS 体为 {"protected":...}，jwk/kid 在 base64url 的 protected 头内，解码后断言。
        var raw = Encoding.UTF8.GetString(handler.Requests[2].Body);
        var jws = JsonSerializer.Deserialize<Dictionary<string, string>>(raw)!;
        var protectedJson = Encoding.UTF8.GetString(
            Convert.FromBase64String(jws["protected"].Replace('-', '+').Replace('_', '/').PadRight((jws["protected"].Length + 3) / 4 * 4, '=')));
        Assert.Contains("\"jwk\"", protectedJson);
        Assert.DoesNotContain("\"kid\"", protectedJson);
        // payload 为 base64url(termsOfServiceAgreed...)。
        var payloadJson = Encoding.UTF8.GetString(
            Convert.FromBase64String(jws["payload"].Replace('-', '+').Replace('_', '/').PadRight((jws["payload"].Length + 3) / 4 * 4, '=')));
        Assert.Contains("termsOfServiceAgreed", payloadJson);
    }

    [Fact]
    public async Task BadNonce_RetriesOnceWithFreshNonce()
    {
        // 请求序列：1=GET directory；2=HEAD nonce；3=POST newAccount 拒 badNonce；
        // 4=HEAD nonce（新 nonce-4）；5=重试成功；6=HEAD nonce；7=POST 订单成功。
        // 客户端对 badNonce 自动换 nonce 重试一次。
        var handler = new SequencedHandler(
            """{"type":"urn:ietf:params:acme:error:badNonce","detail":"x"}""",
            ("""{"status":"pending"}""", "https://a/order/1"));
        var client = new AcmeClient(handler, "https://a/dir", AcmeAccount.Generate());
        await client.NewAccountAsync("admin@example.test");
        var (resp, body) = await client.TestSendAsync("https://a/order/1");
        Assert.True(resp.IsSuccessStatusCode);
        Assert.Equal("pending", body.Status);
        Assert.Equal(7, handler.Requests.Count);
        // 重试请求（第 5 个，0 基下标 4）的 nonce 来自第 4 个请求的 Replay-Nonce（nonce-4）；
        // nonce 在 base64url 的 protected 头内，解码后断言。
        var raw = Encoding.UTF8.GetString(handler.Requests[4].Body);
        var jws = JsonSerializer.Deserialize<Dictionary<string, string>>(raw)!;
        var protectedJson = Encoding.UTF8.GetString(
            Convert.FromBase64String(jws["protected"].Replace('-', '+').Replace('_', '/').PadRight((jws["protected"].Length + 3) / 4 * 4, '=')));
        Assert.Contains("\"nonce\":\"nonce-4\"", protectedJson);
    }

    // ---- 测试桩 ----

    private sealed record CapturedRequest(Uri Url, byte[] Body);

    private sealed class StubHandler : HttpMessageHandler
    {
        private readonly string _responseBody;
        private readonly Dictionary<string, string>? _headers;

        public StubHandler(string responseBody, Dictionary<string, string>? headers = null)
        {
            _responseBody = responseBody;
            _headers = headers;
        }

        public List<CapturedRequest> Requests { get; } = [];

        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
        {
            var body = request.Content is null
                ? Array.Empty<byte>()
                : request.Content.ReadAsByteArrayAsync(ct).GetAwaiter().GetResult();
            Requests.Add(new CapturedRequest(request.RequestUri!, body));
            var resp = new HttpResponseMessage(System.Net.HttpStatusCode.OK)
            {
                Content = new StringContent(_responseBody, Encoding.UTF8, "application/json"),
            };
            if (_headers is not null)
                foreach (var (k, v) in _headers)
                    resp.Headers.TryAddWithoutValidation(k, v);
            resp.Headers.TryAddWithoutValidation("Replay-Nonce", $"nonce-{Requests.Count}");
            return Task.FromResult(resp);
        }
    }

    private sealed class SequencedHandler : HttpMessageHandler
    {
        private readonly string _first;
        private readonly (string Body, string Location) _second;

        public SequencedHandler(string first, (string Body, string Location) second)
        {
            _first = first;
            _second = second;
        }

        public List<CapturedRequest> Requests { get; } = [];

        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
        {
            var body = request.Content is null
                ? Array.Empty<byte>()
                : request.Content.ReadAsByteArrayAsync(ct).GetAwaiter().GetResult();
            Requests.Add(new CapturedRequest(request.RequestUri!, body));
            var idx = Requests.Count;
            // 请求 1=GET directory（正常应答），2=HEAD nonce（正常），3=POST newAccount（badNonce 拒），4+=POST（成功）。
            var resp = new HttpResponseMessage(
                idx == 3 ? System.Net.HttpStatusCode.BadRequest : System.Net.HttpStatusCode.OK)
            {
                Content = new StringContent(
                    idx == 1 ? """{"newNonce":"https://a/n","newAccount":"https://a/acct","newOrder":"https://a/order"}"""
                    : idx == 3 ? _first : _second.Body, Encoding.UTF8, "application/json"),
            };
            if (idx > 2) resp.Headers.Location = new Uri(_second.Location);
            resp.Headers.TryAddWithoutValidation("Replay-Nonce", $"nonce-{idx}");
            return Task.FromResult(resp);
        }
    }
}

/// <summary>测试辅助：暴露 internal SendJwsAsync 供 badNonce 重试用例验证。</summary>
public static class AcmeClientTestExtensions
{
    public static Task<(HttpResponseMessage Resp, AcmeOrderBody Body)> TestSendAsync(
        this AcmeClient client, string url) => client.SendJwsAsync<AcmeOrderBody>(url, null, postAsGet: true);
}
