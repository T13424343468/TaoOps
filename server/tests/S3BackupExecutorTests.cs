using System.Net;
using System.Text;
using TaoOps.Server.Services.S3Backup;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// B2-4① 编码 WP2：S3BackupExecutor 全链（建桶→上传→落桶校验→恢复下载比对）。
/// 用可编程假 S3 服务端覆盖：全绿路径、建桶幂等臂（409/405）、上传失败、
/// 落桶列举未命中、恢复比对不一致、空键/空载荷拒绝、ProbeObjectKey/Payload 形状。
/// </summary>
public class S3BackupExecutorTests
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

    private static S3Client.EndpointOptions Opt() =>
        new("http://10.0.0.5:9000", "taops-backup", "us-east-1", PathStyle: true);

    private static (S3BackupExecutor Exec, FakeS3Handler Handler) MakeExecutor(
        Func<HttpRequestMessage, HttpResponseMessage>? responder = null)
    {
        var handler = new FakeS3Handler();
        if (responder is not null) handler.Responder = responder;
        return (new S3BackupExecutor(new S3Client(new HttpClient(handler))), handler);
    }

    /// <summary>内存桶模拟：PUT /bucket 建桶、PUT 对象存体、GET 回体、LIST 回命中。</summary>
    private sealed class InMemoryS3
    {
        public readonly Dictionary<string, byte[]> Objects = new();
        public HttpStatusCode PutBucketStatus = HttpStatusCode.OK;
        public HttpStatusCode PutObjectStatus = HttpStatusCode.OK;
        public bool OmitKeyFromList = false;
        public byte[]? CorruptGetBody = null;

        public HttpResponseMessage Handle(HttpRequestMessage req)
        {
            var path = req.RequestUri!.AbsolutePath;
            var method = req.Method;
            if (method == HttpMethod.Put && (path == "/taops-backup" || path == "/taops-backup/"))
                return new HttpResponseMessage(PutBucketStatus); // PUT /bucket[/] 建桶
            if (method == HttpMethod.Put)
            {
                if (PutObjectStatus != HttpStatusCode.OK) return new HttpResponseMessage(PutObjectStatus);
                Objects[path] = ReadBody(req);
                return new HttpResponseMessage(HttpStatusCode.OK);
            }
            if (method == HttpMethod.Get && req.RequestUri!.Query.Contains("list-type=2"))
            {
                var prefix = Uri.UnescapeDataString(
                    req.RequestUri.Query.Replace("?list-type=2&prefix=", "").Replace("&continuation-token=", ""));
                // 存储键带桶前缀（路径式 /bucket/key），列举按对象键比对须剥掉桶段
                var hit = Objects.Keys
                    .Select(k => k.StartsWith("/taops-backup/") ? k["/taops-backup/".Length..] : k)
                    .FirstOrDefault(k => !OmitKeyFromList && k == prefix);
                var xml = hit is null
                    ? "<?xml version=\"1.0\"?><ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>"
                    : "<?xml version=\"1.0\"?><ListBucketResult><IsTruncated>false</IsTruncated>" +
                      $"<Contents><Key>{hit}</Key></Contents></ListBucketResult>";
                return new HttpResponseMessage(HttpStatusCode.OK) { Content = new StringContent(xml) };
            }
            if (method == HttpMethod.Get)
            {
                if (!Objects.TryGetValue(path, out var body))
                    return new HttpResponseMessage(HttpStatusCode.NotFound);
                return new HttpResponseMessage(HttpStatusCode.OK)
                { Content = new ByteArrayContent(CorruptGetBody ?? body) };
            }
            if (method == HttpMethod.Delete) { Objects.Remove(path); return new HttpResponseMessage(HttpStatusCode.NoContent); }
            return new HttpResponseMessage(HttpStatusCode.NotImplemented);
        }

        private static byte[] ReadBody(HttpRequestMessage req)
        {
            using var ms = new MemoryStream();
            req.Content?.CopyToAsync(ms).GetAwaiter().GetResult();
            return ms.ToArray();
        }
    }

    private static string ListXml(string bucketPathPrefix, string key, bool omit = false) =>
        omit
            ? "<?xml version=\"1.0\"?><ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>"
            : "<?xml version=\"1.0\"?><ListBucketResult><IsTruncated>false</IsTruncated>" +
              $"<Contents><Key>{key}</Key></Contents></ListBucketResult>";

    [Fact]
    public async Task RunBackup_FullChain_AllGreen()
    {
        var s3 = new InMemoryS3();
        var (exec, handler) = MakeExecutor(s3.Handle);
        var payload = Encoding.UTF8.GetBytes("nightly-backup-payload");

        var result = await exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk,
            "nightly/site.tar.gz", payload);

        Assert.True(result.BucketEnsured);
        Assert.True(result.Uploaded);
        Assert.True(result.ListedInBucket);
        Assert.True(result.RestoreMatches);
        Assert.Equal("nightly/site.tar.gz", result.ObjectKey);
        Assert.Equal(payload.LongLength, result.SizeBytes);
        Assert.Equal(payload, s3.Objects["/taops-backup/nightly/site.tar.gz"]);
        // 请求顺序：建桶 → 上传 → 列举 → 下载
        Assert.Equal(HttpMethod.Put, handler.Requests[0].Method);
        Assert.Equal("/taops-backup/", handler.Requests[0].RequestUri!.AbsolutePath);
        Assert.Equal(HttpMethod.Put, handler.Requests[1].Method);
        Assert.Equal(HttpMethod.Get, handler.Requests[2].Method);
        Assert.Contains("list-type=2", handler.Requests[2].RequestUri!.Query);
        Assert.Equal(HttpMethod.Get, handler.Requests[3].Method);
    }

    [Fact]
    public async Task RunBackup_CreateBucketConflict_TreatedAsIdempotentSuccess()
    {
        var s3 = new InMemoryS3 { PutBucketStatus = HttpStatusCode.Conflict };
        var (exec, _) = MakeExecutor(s3.Handle);
        var result = await exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk,
            "k.bin", Encoding.UTF8.GetBytes("x"));
        Assert.True(result.BucketEnsured);
        Assert.True(result.RestoreMatches);
    }

    [Fact]
    public async Task RunBackup_CreateBucketMethodNotAllowed_TreatedAsIdempotentSuccess()
    {
        var s3 = new InMemoryS3 { PutBucketStatus = HttpStatusCode.MethodNotAllowed };
        var (exec, _) = MakeExecutor(s3.Handle);
        var result = await exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk,
            "k.bin", Encoding.UTF8.GetBytes("x"));
        Assert.True(result.BucketEnsured);
    }

    [Fact]
    public async Task RunBackup_CreateBucketFails_ThrowsReadableError()
    {
        var s3 = new InMemoryS3 { PutBucketStatus = HttpStatusCode.Forbidden };
        var (exec, _) = MakeExecutor(s3.Handle);
        var ex = await Assert.ThrowsAsync<InvalidOperationException>(() =>
            exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk, "k.bin", Encoding.UTF8.GetBytes("x")));
        Assert.Contains("CREATE-BUCKET", ex.Message);
        Assert.Contains("403", ex.Message);
    }

    [Fact]
    public async Task RunBackup_PutFails_ThrowsReadableError()
    {
        var s3 = new InMemoryS3 { PutObjectStatus = HttpStatusCode.ServiceUnavailable };
        var (exec, _) = MakeExecutor(s3.Handle);
        var ex = await Assert.ThrowsAsync<InvalidOperationException>(() =>
            exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk, "k.bin", Encoding.UTF8.GetBytes("x")));
        Assert.Contains("PUT", ex.Message);
        Assert.Contains("503", ex.Message);
    }

    [Fact]
    public async Task RunBackup_ListMissesObject_ThrowsVerificationError()
    {
        var s3 = new InMemoryS3();
        var (exec, _) = MakeExecutor(req =>
        {
            if (req.Method == HttpMethod.Get && req.RequestUri!.Query.Contains("list-type=2"))
                return new HttpResponseMessage(HttpStatusCode.OK)
                { Content = new StringContent(ListXml("", "other.bin", omit: true)) };
            return s3.Handle(req);
        });
        var ex = await Assert.ThrowsAsync<InvalidOperationException>(() =>
            exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk, "k.bin", Encoding.UTF8.GetBytes("x")));
        Assert.Contains("落桶校验失败", ex.Message);
    }

    [Fact]
    public async Task RunBackup_RestoreMismatch_ThrowsCompareError()
    {
        var s3 = new InMemoryS3 { CorruptGetBody = Encoding.UTF8.GetBytes("tampered!") };
        var (exec, _) = MakeExecutor(req =>
        {
            // GET 对象（非列举）返回被篡改内容
            if (req.Method == HttpMethod.Get && !req.RequestUri!.Query.Contains("list-type=2"))
                return new HttpResponseMessage(HttpStatusCode.OK)
                { Content = new ByteArrayContent(s3.CorruptGetBody) };
            return s3.Handle(req);
        });
        var ex = await Assert.ThrowsAsync<InvalidOperationException>(() =>
            exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk, "k.bin", Encoding.UTF8.GetBytes("x")));
        Assert.Contains("恢复比对失败", ex.Message);
    }

    [Fact]
    public async Task RunBackup_EmptyKeyOrPayload_Rejected()
    {
        var (exec, _) = MakeExecutor();
        await Assert.ThrowsAsync<ArgumentException>(() =>
            exec.RunBackupAsync(Opt(), "AK", TestSk, "  ", Encoding.UTF8.GetBytes("x")));
        await Assert.ThrowsAsync<ArgumentException>(() =>
            exec.RunBackupAsync(Opt(), "AK", TestSk, "k.bin", ReadOnlyMemory<byte>.Empty));
    }

    [Fact]
    public async Task RunBackup_SkipBucketEnsure_SkipsCreateBucketRequest()
    {
        var s3 = new InMemoryS3();
        var (exec, handler) = MakeExecutor(s3.Handle);
        await exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk,
            "k.bin", Encoding.UTF8.GetBytes("x"), ensureBucket: false);
        Assert.DoesNotContain(handler.Requests, r =>
            r.Method == HttpMethod.Put && r.RequestUri!.AbsolutePath == "/taops-backup");
    }

    [Fact]
    public async Task Restore_ReturnsObjectBytes()
    {
        var s3 = new InMemoryS3();
        var (exec, _) = MakeExecutor(s3.Handle);
        var payload = new byte[] { 1, 2, 3, 250 };
        await exec.RunBackupAsync(Opt(), "AKIDEXAMPLE", TestSk, "r.bin", payload);
        var restored = await exec.RestoreAsync(Opt(), "AKIDEXAMPLE", TestSk, "r.bin");
        Assert.Equal(payload, restored);
    }

    [Fact]
    public async Task Probe_ListRootSucceeds_ReturnsTrue()
    {
        var (exec, _) = MakeExecutor(req =>
            new HttpResponseMessage(HttpStatusCode.OK)
            { Content = new StringContent("<ListBucketResult></ListBucketResult>") });
        Assert.True(await exec.ProbeAsync(Opt(), "AKIDEXAMPLE", TestSk));
    }

    [Fact]
    public async Task Probe_TargetUnreachable_ThrowsReadableError()
    {
        var (exec, _) = MakeExecutor(_ => throw new HttpRequestException("connection refused"));
        await Assert.ThrowsAsync<HttpRequestException>(() =>
            exec.ProbeAsync(Opt(), "AKIDEXAMPLE", TestSk));
    }

    [Fact]
    public void ProbeObjectKey_HasScopeAndTimestampShape()
    {
        var key = S3BackupExecutor.ProbeObjectKey("target-3");
        Assert.StartsWith("taoops-verify/target-3/", key);
        Assert.EndsWith("/probe.bin", key);
        Assert.NotEqual(key, S3BackupExecutor.ProbeObjectKey("target-3")); // 随机段保证同秒不冲突
    }

    [Fact]
    public void ProbePayload_NonEmptyAndUnique()
    {
        var a = S3BackupExecutor.ProbePayload();
        var b = S3BackupExecutor.ProbePayload();
        Assert.NotEmpty(a);
        Assert.NotEqual(a, b);
    }
}
