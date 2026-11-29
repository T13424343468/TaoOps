using System.Security.Cryptography;
using System.Text;

namespace TaoOps.Server.Services.S3Backup;

/// <summary>
/// S3 签名 v4 纯函数集（B2-4①，选型 T2：S3 协议层自实现，零厂商锁定）。
/// 只覆盖备份所需子集：PUT/GET/DELETE 对象、ListObjectsV2 的请求签名。
/// 口径：签名头方式（Authorization 头），signed headers 固定
/// host;x-amz-content-sha256;x-amz-date；payload 一律 SHA256 落签名（S3 要求）。
/// </summary>
public static class S3SigV4
{
    public const string EmptyPayloadSha256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855";

    /// <summary>SHA256 十六进制（小写）。</summary>
    public static string Sha256Hex(ReadOnlySpan<byte> data) =>
        Convert.ToHexString(SHA256.HashData(data)).ToLowerInvariant();

    /// <summary>SigV4 派生密钥：HMAC 链 kDate→kRegion→kService→kSigning。</summary>
    public static byte[] SigningKey(string secretKey, string date, string region, string service)
    {
        var kDate = Hmac(Encoding.UTF8.GetBytes("AWS4" + secretKey), date);
        var kRegion = Hmac(kDate, region);
        var kService = Hmac(kRegion, service);
        return Hmac(kService, "aws4_request");
    }

    /// <summary>
    /// 构造签名后的请求要素。canonical URI 按 S3 口径：路径段各段一次
    /// URI 编码、保留斜杠、不做路径归一化（与 AWS SDK 对 S3 的约定一致）。
    /// </summary>
    public static (string Authorization, string AmzDate, string PayloadSha256) Sign(
        string method, string host, string path, string queryString,
        string accessKey, string secretKey, string region,
        DateTimeOffset now, ReadOnlySpan<byte> payload)
    {
        var amzDate = now.ToUniversalTime().ToString("yyyyMMdd'T'HHmmss'Z'");
        var date = now.ToUniversalTime().ToString("yyyyMMdd");
        var payloadSha = payload.IsEmpty ? EmptyPayloadSha256 : Sha256Hex(payload);

        var canonicalUri = CanonicalUri(path);
        var canonicalHeaders =
            $"host:{host.ToLowerInvariant()}\n" +
            $"x-amz-content-sha256:{payloadSha}\n" +
            $"x-amz-date:{amzDate}\n";
        const string signedHeaders = "host;x-amz-content-sha256;x-amz-date";

        var canonicalRequest = string.Join('\n',
            method, canonicalUri, queryString, canonicalHeaders, signedHeaders, payloadSha);

        var scope = $"{date}/{region}/s3/aws4_request";
        var stringToSign = string.Join('\n',
            "AWS4-HMAC-SHA256", amzDate, scope, Sha256Hex(Encoding.UTF8.GetBytes(canonicalRequest)));

        var kSigning = SigningKey(secretKey, date, region, "s3");
        var signature = Convert.ToHexString(Hmac(kSigning, stringToSign)).ToLowerInvariant();

        var authorization =
            $"AWS4-HMAC-SHA256 Credential={accessKey}/{scope}, SignedHeaders={signedHeaders}, Signature={signature}";
        return (authorization, amzDate, payloadSha);
    }

    /// <summary>S3 canonical URI：逐段 EscapeDataString，保留 '/'，不合并斜杠。</summary>
    public static string CanonicalUri(string path)
    {
        if (string.IsNullOrEmpty(path) || path == "/") return "/";
        var segments = path.Split('/', StringSplitOptions.RemoveEmptyEntries);
        return "/" + string.Join('/', segments.Select(s =>
            Uri.EscapeDataString(s).Replace("+", "%20")));
    }

    private static byte[] Hmac(byte[] key, string data)
    {
        using var hmac = new HMACSHA256(key);
        return hmac.ComputeHash(Encoding.UTF8.GetBytes(data));
    }
}
