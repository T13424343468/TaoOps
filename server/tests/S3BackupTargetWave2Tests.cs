using System.Net;
using System.Security.Cryptography;
using System.Text;
using TaoOps.Server.Security;
using TaoOps.Server.Services.S3Backup;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// B2-4① S3BackupTarget 第二波：S3Client 全路径（mock HttpMessageHandler 实弹签名头断言、
/// 失败态、ListV2 查询参数臂）、SecretCipher 损坏密钥重生成与短密文拒绝、
/// S3TargetStore 损坏 JSON/缺省 region/短 AK 掩码/空库删除臂。
/// </summary>
public class S3BackupTargetWave2Tests
{
    private const string TestSk = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY";

    /// <summary>可编程假 S3 服务端：记录请求，按脚本回响应。</summary>
    private sealed class FakeS3Handler : HttpMessageHandler
    {
        public readonly List<HttpRequestMessage> Requests = [];
        public Func<HttpRequestMessage, HttpResponseMessage> Responder { get; set; } =
            _ => new HttpResponseMessage(HttpStatusCode.OK);

        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request,
            CancellationToken cancellationToken)
        {
            Requests.Add(request);
            return Task.FromResult(Responder(request));
        }
    }

    private static S3Client.EndpointOptions PathStyleOpt() =>
        new("http://10.0.0.5:9000", "taops-backup", "us-east-1", PathStyle: true);

    [Fact]
    public async Task PutObject_SendsSignedRequestWithPathStyleUri()
    {
        var handler = new FakeS3Handler();
        var client = new S3Client(new HttpClient(handler));
        await client.PutObjectAsync(PathStyleOpt(), "AKIDEXAMPLE", TestSk,
            "nightly/site.tar.gz", Encoding.UTF8.GetBytes("payload"), default);

        var req = handler.Requests.Single();
        Assert.Equal("http://10.0.0.5:9000/taops-backup/nightly/site.tar.gz", req.RequestUri!.ToString());
        Assert.Equal(HttpMethod.Put, req.Method);
        Assert.NotNull(req.Content);
        var auth = req.Headers.GetValues("Authorization").Single();
        Assert.StartsWith("AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/", auth);
        Assert.Contains("SignedHeaders=host;x-amz-content-sha256;x-amz-date", auth);
        Assert.True(req.Headers.Contains("x-amz-date"));
        Assert.True(req.Headers.Contains("x-amz-content-sha256"));
    }

    [Fact]
    public async Task GetObject_ReturnsBodyAndSignsEmptyPayload()
    {
        var handler = new FakeS3Handler { Responder = _ =>
        {
            var resp = new HttpResponseMessage(HttpStatusCode.OK)
            { Content = new ByteArrayContent(Encoding.UTF8.GetBytes("restored-bytes")) };
            return resp;
        } };
        var client = new S3Client(new HttpClient(handler));
        var body = await client.GetObjectAsync(PathStyleOpt(), "AKIDEXAMPLE", TestSk,
            "nightly/site.tar.gz", default);

        Assert.Equal("restored-bytes", Encoding.UTF8.GetString(body));
        var req = handler.Requests.Single();
        Assert.Equal(HttpMethod.Get, req.Method);
        Assert.Null(req.Content);
        Assert.Contains("x-amz-content-sha256:", req.Headers.ToString());
    }

    [Fact]
    public async Task DeleteObject_UsesDeleteMethod()
    {
        var handler = new FakeS3Handler();
        var client = new S3Client(new HttpClient(handler));
        await client.DeleteObjectAsync(PathStyleOpt(), "AKIDEXAMPLE", TestSk, "nightly/old.tar.gz", default);

        var req = handler.Requests.Single();
        Assert.Equal(HttpMethod.Delete, req.Method);
        Assert.Equal("http://10.0.0.5:9000/taops-backup/nightly/old.tar.gz", req.RequestUri!.ToString());
    }

    [Fact]
    public async Task ListObjectsV2_IncludesPrefixAndContinuationToken()
    {
        var handler = new FakeS3Handler { Responder = _ =>
        {
            var resp = new HttpResponseMessage(HttpStatusCode.OK)
            { Content = new StringContent("<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>a.tar.gz</Key></Contents></ListBucketResult>") };
            return resp;
        } };
        var client = new S3Client(new HttpClient(handler));
        var (keys, truncated) = await client.ListObjectsV2Async(PathStyleOpt(), "AKIDEXAMPLE", TestSk,
            prefix: "nightly/", continuationToken: "tok-1", default);

        Assert.Equal(["a.tar.gz"], keys);
        Assert.False(truncated);
        var req = handler.Requests.Single();
        Assert.Contains("list-type=2", req.RequestUri!.Query);
        Assert.Contains("prefix=nightly%2F", req.RequestUri.Query);
        Assert.Contains("continuation-token=tok-1", req.RequestUri.Query);
    }

    [Fact]
    public async Task ListObjectsV2_NoPrefixOmitsQueryParams()
    {
        var handler = new FakeS3Handler { Responder = _ => new HttpResponseMessage(HttpStatusCode.OK)
        { Content = new StringContent("<ListBucketResult></ListBucketResult>") } };
        var client = new S3Client(new HttpClient(handler));
        await client.ListObjectsV2Async(PathStyleOpt(), "AKIDEXAMPLE", TestSk, null, null, default);

        var req = handler.Requests.Single();
        Assert.Equal("?list-type=2", req.RequestUri!.Query);
    }

    [Fact]
    public async Task FailureStatus_ThrowsReadableErrorNotRawCode()
    {
        var handler = new FakeS3Handler { Responder = _ =>
        {
            var resp = new HttpResponseMessage(HttpStatusCode.Forbidden) { ReasonPhrase = "Forbidden" };
            return resp;
        } };
        var client = new S3Client(new HttpClient(handler));
        var ex = await Assert.ThrowsAsync<InvalidOperationException>(() =>
            client.GetObjectAsync(PathStyleOpt(), "AKIDEXAMPLE", TestSk, "nightly/x", default));
        Assert.Contains("S3 GET nightly/x 失败：HTTP 403", ex.Message);
    }

    [Fact]
    public async Task FailureStatus_LongReasonPhraseTruncated()
    {
        var handler = new FakeS3Handler { Responder = _ => new HttpResponseMessage(HttpStatusCode.Forbidden)
        { ReasonPhrase = new string('x', 300) } };
        var client = new S3Client(new HttpClient(handler));
        var ex = await Assert.ThrowsAsync<InvalidOperationException>(() =>
            client.DeleteObjectAsync(PathStyleOpt(), "AKIDEXAMPLE", TestSk, "k", default));
        // 截断到 200 字符，不整段直出
        Assert.True(ex.Message.Length < 260);
    }

    // 注：EnsureOk 的 ReasonPhrase ?? "" null 臂经实拍定性为防御性不可达——
    // HttpResponseMessage.ReasonPhrase 置 null 时 .NET 回填状态码标准短语，
    // getter 恒非 null。已入《对账表-豁免清单》。

    // ---- SecretCipher 边缘 ----

    [Fact]
    public void SecretCipher_ShortBlobRejected()
    {
        var key = RandomNumberGenerator.GetBytes(32);
        Assert.ThrowsAny<CryptographicException>(() => SecretCipher.Decrypt(key, [1, 2, 3]));
    }

    [Fact]
    public void SecretCipher_CorruptKeyFileRegenerated()
    {
        var dir = Path.Combine(Path.GetTempPath(), "taops-cipher2-" + Guid.NewGuid().ToString("N"));
        try
        {
            Directory.CreateDirectory(dir);
            File.WriteAllBytes(Path.Combine(dir, "secret.key"), [1, 2, 3]); // 长度异常=损坏
            var k = SecretCipher.LoadOrCreateKey(dir);
            Assert.Equal(32, k.Length);
            // 重生成后再次读取稳定
            var k2 = SecretCipher.LoadOrCreateKey(dir);
            Assert.Equal(k, k2);
        }
        finally { Directory.Delete(dir, recursive: true); }
    }

    // ---- S3TargetStore 边缘 ----

    [Fact]
    public void Store_CorruptJsonFallsBackToEmpty()
    {
        var dir = Path.Combine(Path.GetTempPath(), "taops-s3c-" + Guid.NewGuid().ToString("N"));
        try
        {
            Directory.CreateDirectory(Path.Combine(dir, "backup"));
            File.WriteAllText(Path.Combine(dir, "backup", "s3_targets.json"), "{not-json");
            var store = new S3TargetStore(dir, RandomNumberGenerator.GetBytes(32));
            Assert.Empty(store.Load());
            // "null" 字面量臂：Deserialize 返回 null → 回退空集（口径同 KubeClusterStore 三态）
            File.WriteAllText(Path.Combine(dir, "backup", "s3_targets.json"), "null");
            Assert.Empty(store.Load());
        }
        finally { Directory.Delete(dir, recursive: true); }
    }

    [Fact]
    public void Store_EmptyRegionDefaultsAndShortAkMasked()
    {
        var store = new S3TargetStore(
            Path.Combine(Path.GetTempPath(), "taops-s3d-" + Guid.NewGuid().ToString("N")),
            RandomNumberGenerator.GetBytes(32));
        var t = store.Add("n", "http://10.0.0.5:9000", "b", "  ", true, "ABCD", TestSk);
        Assert.Equal("us-east-1", t.Region);
        Assert.Equal("••••", store.MaskAccessKey(t)); // AK 长度 ≤4 全掩码
    }

    [Fact]
    public void Store_RemoveOnFreshStoreReturnsFalse()
    {
        var store = new S3TargetStore(
            Path.Combine(Path.GetTempPath(), "taops-s3e-" + Guid.NewGuid().ToString("N")),
            RandomNumberGenerator.GetBytes(32));
        Assert.False(store.Remove(42));
        Assert.Empty(store.Load());
    }
}
