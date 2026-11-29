using System.Text;

namespace TaoOps.Server.Services.S3Backup;

/// <summary>
/// S3 备份执行器（B2-4① 编码 WP2）：把一次备份文件送上 S3 兼容目标并完成
/// PRD v0.5 验收链——建桶（幂等）→ 备份上传 → 文件落桶校验（ListObjectsV2 前缀命中）→
/// 恢复下载还原比对（字节级一致）。任何一步失败抛 <see cref="InvalidOperationException"/>
/// 并带可读原因（口径同 S3Client）；全链通过才返回 <see cref="BackupRunResult"/>。
/// 凭据由调用方（S3TargetStore.Unseal）解密后传入，本类不落明文日志。
/// </summary>
public sealed class S3BackupExecutor
{
    /// <summary>一次备份执行的全链结果（仅全绿时产生）。</summary>
    public sealed record BackupRunResult(
        string ObjectKey, long SizeBytes, bool BucketEnsured,
        bool Uploaded, bool ListedInBucket, bool RestoreMatches, long ElapsedMs);

    private readonly S3Client _client;

    public S3BackupExecutor(S3Client client) => _client = client;

    /// <summary>
    /// 执行一次备份上传全链。<paramref name="ensureBucket"/> 为 false 时跳过建桶
    /// （真实云桶可能无建桶权限，届时由调用方关闭该步）。
    /// </summary>
    public async Task<BackupRunResult> RunBackupAsync(
        S3Client.EndpointOptions opt, string accessKey, string secretKey,
        string objectKey, ReadOnlyMemory<byte> content,
        bool ensureBucket = true, CancellationToken ct = default)
    {
        if (string.IsNullOrWhiteSpace(objectKey))
            throw new ArgumentException("备份对象键不能为空。");
        if (content.Length == 0)
            throw new ArgumentException("备份内容不能为空。");

        var sw = System.Diagnostics.Stopwatch.StartNew();

        if (ensureBucket)
            await _client.CreateBucketAsync(opt, accessKey, secretKey, ct).ConfigureAwait(false);

        await _client.PutObjectAsync(opt, accessKey, secretKey, objectKey, content, ct)
            .ConfigureAwait(false);

        // 落桶校验：前缀列举必须命中本对象（防"上传返回 200 但对象不可见"的假成功）。
        var (keys, _) = await _client.ListObjectsV2Async(opt, accessKey, secretKey,
            prefix: objectKey, ct: ct).ConfigureAwait(false);
        var listed = keys.Contains(objectKey, StringComparer.Ordinal);
        if (!listed)
            throw new InvalidOperationException(
                $"S3 备份落桶校验失败：列举前缀 {objectKey} 未命中对象（上传返回成功但对象不可见）。");

        // 恢复下载比对：字节级还原一致才算验收链闭环。
        var restored = await _client.GetObjectAsync(opt, accessKey, secretKey, objectKey, ct)
            .ConfigureAwait(false);
        var matches = restored.AsSpan().SequenceEqual(content.Span);
        if (!matches)
            throw new InvalidOperationException(
                $"S3 备份恢复比对失败：下载内容与上传原文不一致（{restored.Length}B vs {content.Length}B）。");

        return new BackupRunResult(objectKey, content.Length, ensureBucket,
            Uploaded: true, listed, matches, sw.ElapsedMilliseconds);
    }

    /// <summary>恢复下载：按对象键取回备份内容（还原侧入口，比对由调用方做）。</summary>
    public Task<byte[]> RestoreAsync(S3Client.EndpointOptions opt, string accessKey,
        string secretKey, string objectKey, CancellationToken ct = default) =>
        _client.GetObjectAsync(opt, accessKey, secretKey, objectKey, ct);

    /// <summary>目标连通性探测：列举桶根（prefix 为空），成功即视为目标可用。</summary>
    public async Task<bool> ProbeAsync(S3Client.EndpointOptions opt, string accessKey,
        string secretKey, CancellationToken ct = default)
    {
        await _client.ListObjectsV2Async(opt, accessKey, secretKey, prefix: null, ct: ct)
            .ConfigureAwait(false);
        return true;
    }

    /// <summary>生成验收链探测对象键（时间戳+随机段，同秒多次调用也不冲突）。</summary>
    public static string ProbeObjectKey(string scope) =>
        $"taoops-verify/{scope}/{DateTimeOffset.UtcNow:yyyyMMdd-HHmmss}-{Guid.NewGuid().ToString("N")[..8]}/probe.bin";

    /// <summary>生成验收链探测载荷（内容含随机段，确保非平凡比对）。</summary>
    public static byte[] ProbePayload()
    {
        var stamp = Encoding.UTF8.GetBytes(
            $"taoops-backup-probe-{DateTimeOffset.UtcNow:O}-{Guid.NewGuid():N}");
        return stamp;
    }
}
