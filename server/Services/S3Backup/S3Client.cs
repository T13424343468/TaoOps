using System.Net;
using System.Text;

namespace TaoOps.Server.Services.S3Backup;

/// <summary>
/// S3 备份目标客户端（B2-4①）：仅备份所需子集——CreateBucket / PutObject / GetObject /
/// DeleteObject / ListObjectsV2。签名 v4 走 <see cref="S3SigV4"/>；
/// 支持虚拟主机式与路径式（path_style，SeaweedFS/MinIO 本地靶默认路径式）。
/// 不实现完整 S3 客户端面（契约边界：不做 IAM/分片上传/预签名 URL）。
/// </summary>
public sealed class S3Client
{
    /// <summary>S3 目标连接要素（凭据由调用方解密后传入，本类不落明文日志）。</summary>
    public sealed record EndpointOptions(string Endpoint, string Bucket, string Region, bool PathStyle);

    private readonly HttpClient _http;

    public S3Client(HttpClient http) => _http = http;

    public async Task PutObjectAsync(EndpointOptions opt, string accessKey, string secretKey,
        string key, ReadOnlyMemory<byte> content, CancellationToken ct = default)
    {
        using var request = BuildRequest(HttpMethod.Put, opt, accessKey, secretKey, key,
            query: "", content: content);
        using var resp = await _http.SendAsync(request, ct).ConfigureAwait(false);
        EnsureOk(resp, "PUT", key);
    }

    public async Task<byte[]> GetObjectAsync(EndpointOptions opt, string accessKey, string secretKey,
        string key, CancellationToken ct = default)
    {
        using var request = BuildRequest(HttpMethod.Get, opt, accessKey, secretKey, key,
            query: "", content: ReadOnlyMemory<byte>.Empty);
        using var resp = await _http.SendAsync(request, ct).ConfigureAwait(false);
        EnsureOk(resp, "GET", key);
        return await resp.Content.ReadAsByteArrayAsync(ct).ConfigureAwait(false);
    }

    public async Task DeleteObjectAsync(EndpointOptions opt, string accessKey, string secretKey,
        string key, CancellationToken ct = default)
    {
        using var request = BuildRequest(HttpMethod.Delete, opt, accessKey, secretKey, key,
            query: "", content: ReadOnlyMemory<byte>.Empty);
        using var resp = await _http.SendAsync(request, ct).ConfigureAwait(false);
        EnsureOk(resp, "DELETE", key);
    }

    /// <summary>ListObjectsV2 单页列举；返回对象 key 列表与是否截断。</summary>
    public async Task<(IReadOnlyList<string> Keys, bool IsTruncated)> ListObjectsV2Async(
        EndpointOptions opt, string accessKey, string secretKey,
        string? prefix = null, string? continuationToken = null, CancellationToken ct = default)
    {
        var queryParts = new List<string> { "list-type=2" };
        if (!string.IsNullOrEmpty(prefix))
            queryParts.Add("prefix=" + Uri.EscapeDataString(prefix));
        if (!string.IsNullOrEmpty(continuationToken))
            queryParts.Add("continuation-token=" + Uri.EscapeDataString(continuationToken));
        var query = string.Join("&", queryParts);

        using var request = BuildRequest(HttpMethod.Get, opt, accessKey, secretKey,
            key: "", query: query, content: ReadOnlyMemory<byte>.Empty);
        using var resp = await _http.SendAsync(request, ct).ConfigureAwait(false);
        EnsureOk(resp, "LIST", prefix ?? "/");

        var xml = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
        return ParseListV2(xml);
    }

    internal static (IReadOnlyList<string> Keys, bool IsTruncated) ParseListV2(string xml)
    {
        var keys = new List<string>();
        foreach (var (open, close) in new[] { ("<Key>", "</Key>"), ("<key>", "</key>") })
        {
            var start = 0;
            while (true)
            {
                var s = xml.IndexOf(open, start, StringComparison.Ordinal);
                if (s < 0) break;
                var e = xml.IndexOf(close, s + open.Length, StringComparison.Ordinal);
                if (e < 0) break;
                keys.Add(Uri.UnescapeDataString(xml[(s + open.Length)..e]));
                start = e + close.Length;
            }
            if (keys.Count > 0) break; // 首个命中的标签风格即采信
        }
        var truncated = xml.Contains("<IsTruncated>true</IsTruncated>", StringComparison.Ordinal);
        return (keys, truncated);
    }

    private HttpRequestMessage BuildRequest(HttpMethod method, EndpointOptions opt,
        string accessKey, string secretKey, string key, string query,
        ReadOnlyMemory<byte> content)
    {
        var path = ObjectPath(opt, key);
        var uri = new UriBuilder(opt.Endpoint.TrimEnd('/') + path)
        { Query = query == "" ? null : query }.Uri;

        var (authorization, amzDate, payloadSha) = S3SigV4.Sign(
            method.Method, uri.Authority, uri.AbsolutePath, uri.Query.TrimStart('?'),
            accessKey, secretKey, opt.Region, DateTimeOffset.UtcNow,
            content.Span);

        var request = new HttpRequestMessage(method, uri);
        request.Headers.Host = uri.Authority;
        request.Headers.TryAddWithoutValidation("Authorization", authorization);
        request.Headers.TryAddWithoutValidation("x-amz-date", amzDate);
        request.Headers.TryAddWithoutValidation("x-amz-content-sha256", payloadSha);
        if (method == HttpMethod.Put && content.Length > 0)
            request.Content = new ByteArrayContent(content.ToArray());
        return request;
    }

    /// <summary>路径式：/bucket/key；虚拟主机式：/key（bucket 在主机名里）。</summary>
    internal static string ObjectPath(EndpointOptions opt, string key) =>
        opt.PathStyle
            ? "/" + opt.Bucket + (key.Length == 0 ? "/" : "/" + key)
            : (key.Length == 0 ? "/" : "/" + key);

    /// <summary>建桶（B2-4① 验收链第一步）。桶已存在（409/405）按幂等成功处理。</summary>
    public async Task CreateBucketAsync(EndpointOptions opt, string accessKey, string secretKey,
        CancellationToken ct = default)
    {
        using var request = BuildRequest(HttpMethod.Put, opt, accessKey, secretKey,
            key: "", query: "", content: ReadOnlyMemory<byte>.Empty);
        using var resp = await _http.SendAsync(request, ct).ConfigureAwait(false);
        if (resp.IsSuccessStatusCode) return;
        if (resp.StatusCode is HttpStatusCode.Conflict or HttpStatusCode.MethodNotAllowed) return;
        EnsureOk(resp, "CREATE-BUCKET", opt.Bucket);
    }

    private static void EnsureOk(HttpResponseMessage resp, string op, string key)
    {
        if (resp.IsSuccessStatusCode) return;
        var reason = resp.ReasonPhrase ?? "";
        if (reason.Length > 200) reason = reason[..200];
        throw new InvalidOperationException($"S3 {op} {key} 失败：HTTP {(int)resp.StatusCode} {reason}");
    }
}
