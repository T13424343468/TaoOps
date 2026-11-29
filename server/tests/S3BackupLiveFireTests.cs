using System.Text;
using TaoOps.Server.Services.S3Backup;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// B2-4① 编码 WP2 实弹验证：S3BackupExecutor 对真实 SeaweedFS（scripts/testenv/weed-testenv.sh 起靶）
/// 跑 PRD v0.5 验收链——建桶→备份上传→文件落桶校验→恢复下载还原一致。
/// 仅在实弹脚本注入 TAOOPS_S3_LIVE_ENDPOINT 时执行；普通单测环境静默通过（不冒充实弹）。
/// </summary>
public class S3BackupLiveFireTests
{
    [Fact]
    public async Task SeaweedFS_LiveFire_FullChain()
    {
        var endpoint = Environment.GetEnvironmentVariable("TAOOPS_S3_LIVE_ENDPOINT");
        if (string.IsNullOrEmpty(endpoint))
            return; // 未注入实弹环境：静默跳过，实弹证据由 scripts/testenv/s3-live-fire.sh 留证

        var bucket = Environment.GetEnvironmentVariable("TAOOPS_S3_LIVE_BUCKET") ?? "taoops-live";
        var opt = new S3Client.EndpointOptions(endpoint, bucket, "us-east-1", PathStyle: true);
        var executor = new S3BackupExecutor(new S3Client(new HttpClient
        { Timeout = TimeSpan.FromSeconds(30) }));

        var payload = Encoding.UTF8.GetBytes(
            $"taoops-live-fire-{DateTimeOffset.UtcNow:O}-{Guid.NewGuid():N}");
        var key = $"live-fire/{DateTimeOffset.UtcNow:yyyyMMdd-HHmmss}/{Guid.NewGuid().ToString("N")[..8]}.bin";

        // 全链：建桶（幂等）→ 上传 → 落桶校验 → 恢复下载比对；任一步失败即抛可读异常
        var result = await executor.RunBackupAsync(opt, "test", "test", key, payload);

        Assert.True(result.BucketEnsured);
        Assert.True(result.Uploaded);
        Assert.True(result.ListedInBucket);
        Assert.True(result.RestoreMatches);
        Assert.Equal(payload.LongLength, result.SizeBytes);

        // 恢复侧独立取回再比对一次（还原一致性双验）
        var restored = await executor.RestoreAsync(opt, "test", "test", key);
        Assert.Equal(payload, restored);

        // 清理探测对象，保持靶场整洁
        await new S3Client(new HttpClient()).DeleteObjectAsync(opt, "test", "test", key);
    }
}
