using System.Formats.Asn1;
using System.Security.Cryptography;
using System.Text.Json;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// ACME 账号密钥（ES256/P-256）：JWK 导出、Thumbprint（RFC 7638 规范化 JSON 的 SHA-256
/// base64url）、JWS 签名（r||s 各 32 字节定长，零填充）。密钥可从 PEM 持久化加载
/// （dataDir/acme/account.key），保证跨进程账号幂等（newAccount 已注册返回 200）。
/// </summary>
public sealed class AcmeAccount : IDisposable
{
    private readonly ECDsa _key;

    public AcmeAccount(ECDsa key) => _key = key;

    public string? Kid { get; private set; }

    public void SetKid(string kid) => Kid = kid;

    /// <summary>生成新账号密钥（P-256）。</summary>
    public static AcmeAccount Generate() => new(ECDsa.Create(ECCurve.NamedCurves.nistP256));

    /// <summary>从 PEM（PK#8 SEC1 内部为 EC PRIVATE KEY/PUBLIC KEY 均可，统一用 ExportPkcs8PrivateKey）加载。</summary>
    public static AcmeAccount FromPem(string pem)
    {
        var ecdh = ECDsa.Create();
        ecdh.ImportFromPem(pem);
        return new AcmeAccount(ecdh);
    }

    /// <summary>导出私钥 PEM（PK#8），供落盘复用。</summary>
    public string ExportPem() => _key.ExportPkcs8PrivateKeyPem();

    /// <summary>公钥 JWK（RFC 7517）：kty/crv/x/y，base64url 无填充；供 newAccount 首次请求携带。</summary>
    public Dictionary<string, string> PublicJwk()
    {
        var p = _key.ExportParameters(false);
        return new Dictionary<string, string>
        {
            ["kty"] = "EC",
            ["crv"] = "P-256",
            ["x"] = AcmeClient.B64Url(p.Q.X!),
            ["y"] = AcmeClient.B64Url(p.Q.Y!),
        };
    }

    /// <summary>Thumbprint（RFC 7638）：对按字典序排列的 JWK 规范化 JSON 做 SHA-256，base64url 无填充。</summary>
    public string Thumbprint()
    {
        var p = _key.ExportParameters(false);
        // RFC 7638：必需成员按字典序（crv/kty/x/y），值与 JWK 一致，无空白。
        var canonical = JsonSerializer.Serialize(new Dictionary<string, string>
        {
            ["crv"] = "P-256",
            ["kty"] = "EC",
            ["x"] = AcmeClient.B64Url(p.Q.X!),
            ["y"] = AcmeClient.B64Url(p.Q.Y!),
        });
        using var sha = SHA256.Create();
        return AcmeClient.B64Url(sha.ComputeHash(System.Text.Encoding.UTF8.GetBytes(canonical)));
    }

    /// <summary>JWS ES256 签名：SHA-256 摘要 + ECDSA，输出 r||s 各 32 字节定长（零填充）base64url。</summary>
    public string Sign(byte[] signingInput)
    {
        var p1363 = _key.SignData(signingInput, HashAlgorithmName.SHA256, DSASignatureFormat.IeeeP1363FixedFieldConcatenation);
        return AcmeClient.B64Url(p1363);
    }

    /// <summary>DER ECDSA 签名转 P1363 定长 r||s（JWS 要求）。保留供外部 DER 签名（如导入密钥链路）转换。</summary>
    internal static byte[] DerToP1363(byte[] derSig)
    {
        var reader = new AsnReader(derSig, AsnEncodingRules.DER);
        var seq = reader.ReadSequence();
        var r = seq.ReadIntegerBytes().ToArray();
        var s = seq.ReadIntegerBytes().ToArray();
        reader.ThrowIfNotEmpty();
        return Pad32(r).Concat(Pad32(s)).ToArray();
    }

    private static byte[] Pad32(byte[] v)
    {
        if (v.Length > 32) return v[^32..];
        var buf = new byte[32];
        Buffer.BlockCopy(v, 0, buf, 32 - v.Length, v.Length);
        return buf;
    }

    public void Dispose() => _key.Dispose();
}
