using System.Security.Cryptography;
using System.Text;
using TaoOps.Server.Security;
using TaoOps.Server.Services.S3Backup;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// B2-4① S3BackupTarget 核心模块测试：签名 v4（AWS 官方派生链向量交叉验证）、
/// canonical URI、ListV2 解析、目标存储密文落盘与 CRUD、SecretCipher 往返。
/// 测试向量由独立实现（Python hashlib/hmac）按 AWS SigV4 规范计算，
/// 派生链与 AWS 文档示例 kSigning=f4780e2d… 一致。
/// </summary>
public class S3BackupTargetTests
{
    private const string TestSk = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY";
    private const string TestAk = "AKIDEXAMPLE";

    // ---- S3SigV4 ----

    [Fact]
    public void SigningKey_MatchesAwsDocumentedDerivation()
    {
        // AWS 文档示例：date=20120215, region=us-east-1, service=iam
        var k = S3SigV4.SigningKey(TestSk, "20120215", "us-east-1", "iam");
        Assert.Equal("f4780e2d9f65fa895f9c67b32ce1baf0b0d8a43505a000a1a9e090d414db404d",
            Convert.ToHexString(k).ToLowerInvariant());
    }

    [Fact]
    public void Sign_GetVanilla_MatchesIndependentImplementation()
    {
        // 独立实现（Python）对 get-vanilla 场景的期望签名
        const string expected = "4a57a9b66302b918923f101b20f6be667a12693f84a1e13a9a8b877028bef358";
        var now = new DateTimeOffset(2015, 8, 30, 12, 36, 0, TimeSpan.Zero);
        var (auth, amzDate, payloadSha) = S3SigV4.Sign("GET", "example.amazonaws.com", "/",
            "", TestAk, TestSk, "us-east-1", now, ReadOnlySpan<byte>.Empty);

        Assert.Equal("20150830T123600Z", amzDate);
        Assert.Equal(S3SigV4.EmptyPayloadSha256, payloadSha);
        Assert.Contains("Credential=AKIDEXAMPLE/20150830/us-east-1/s3/aws4_request", auth);
        Assert.Contains("SignedHeaders=host;x-amz-content-sha256;x-amz-date", auth);
        Assert.Contains($"Signature={expected}", auth);
    }

    [Fact]
    public void Sign_PutObjectWithPathStyle_MatchesIndependentImplementation()
    {
        // 独立实现（Python）对 PUT /taops-backup/nightly/site.tar.gz 的期望签名
        const string expected = "33c1896451a67546d7a918184c8c59dc2f64ccfef4a54d6b6a24125dd3824c12";
        var body = Encoding.UTF8.GetBytes("taops-backup-payload");
        var now = new DateTimeOffset(2026, 11, 29, 4, 0, 0, TimeSpan.Zero);
        var (auth, _, payloadSha) = S3SigV4.Sign("PUT", "10.0.0.5:9000",
            "/taops-backup/nightly/site.tar.gz", "", TestAk, TestSk, "us-east-1", now, body);

        Assert.Equal("5990ade17f70d797f0187218bc78239cc1af2395001e4ddeedb024edcaf4c20f", payloadSha);
        Assert.Contains($"Signature={expected}", auth);
    }

    [Fact]
    public void CanonicalUri_PreservesSlashesAndEncodesSegments()
    {
        Assert.Equal("/", S3SigV4.CanonicalUri(""));
        Assert.Equal("/", S3SigV4.CanonicalUri("/"));
        Assert.Equal("/taops-backup/nightly/site.tar.gz",
            S3SigV4.CanonicalUri("/taops-backup/nightly/site.tar.gz"));
        Assert.Equal("/taops%20dir/a%2Bb.txt", S3SigV4.CanonicalUri("/taops dir/a+b.txt"));
    }

    // ---- S3Client 解析与路径 ----

    [Fact]
    public void ParseListV2_ExtractsKeysAndTruncation()
    {
        const string xml = @"<?xml version=""1.0""?><ListBucketResult>
            <IsTruncated>true</IsTruncated>
            <Contents><Key>nightly/site.tar.gz</Key></Contents>
            <Contents><Key>nightly/db.sql</Key></Contents></ListBucketResult>";
        var (keys, truncated) = S3Client.ParseListV2(xml);
        Assert.Equal(2, keys.Count);
        Assert.Equal("nightly/site.tar.gz", keys[0]);
        Assert.Equal("nightly/db.sql", keys[1]);
        Assert.True(truncated);
    }

    [Fact]
    public void ParseListV2_EmptyResult()
    {
        var (keys, truncated) = S3Client.ParseListV2("<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>");
        Assert.Empty(keys);
        Assert.False(truncated);
    }

    [Fact]
    public void ObjectPath_PathStyleAndVirtualHost()
    {
        var pathStyle = new S3Client.EndpointOptions("http://10.0.0.5:9000", "taops-backup", "us-east-1", PathStyle: true);
        var virtualHost = new S3Client.EndpointOptions("https://s3.us-east-1.amazonaws.com", "taops-backup", "us-east-1", PathStyle: false);
        Assert.Equal("/taops-backup/nightly/site.tar.gz", S3Client.ObjectPath(pathStyle, "nightly/site.tar.gz"));
        Assert.Equal("/taops-backup/", S3Client.ObjectPath(pathStyle, ""));
        Assert.Equal("/nightly/site.tar.gz", S3Client.ObjectPath(virtualHost, "nightly/site.tar.gz"));
        Assert.Equal("/", S3Client.ObjectPath(virtualHost, ""));
    }

    // ---- SecretCipher ----

    [Fact]
    public void SecretCipher_RoundTrip_AndTamperDetection()
    {
        var key = RandomNumberGenerator.GetBytes(32);
        var blob = SecretCipher.EncryptString(key, "AKIAIOSFODNN7EXAMPLE");
        Assert.Equal("AKIAIOSFODNN7EXAMPLE", SecretCipher.DecryptString(key, blob));
        Assert.NotEqual<byte>(Encoding.UTF8.GetBytes("AKIAIOSFODNN7EXAMPLE"), blob);

        // 篡改密文一位必须解密失败（GCM 完整性），不回退明文
        var tampered = blob.ToArray();
        tampered[^1] ^= 0xFF;
        Assert.ThrowsAny<CryptographicException>(() => SecretCipher.DecryptString(key, tampered));
    }

    [Fact]
    public void SecretCipher_LoadOrCreateKey_PersistsAndReuses()
    {
        var dir = Path.Combine(Path.GetTempPath(), "taops-cipher-" + Guid.NewGuid().ToString("N"));
        try
        {
            var k1 = SecretCipher.LoadOrCreateKey(dir);
            var k2 = SecretCipher.LoadOrCreateKey(dir);
            Assert.Equal(32, k1.Length);
            Assert.Equal(k1, k2);
            Assert.True(File.Exists(Path.Combine(dir, "secret.key")));
        }
        finally { Directory.Delete(dir, recursive: true); }
    }

    // ---- S3TargetStore ----

    private static byte[] Key() => RandomNumberGenerator.GetBytes(32);

    private static string TempDir()
    {
        var dir = Path.Combine(Path.GetTempPath(), "taops-s3store-" + Guid.NewGuid().ToString("N"));
        Directory.CreateDirectory(dir);
        return dir;
    }

    [Fact]
    public void Store_AddLoadRemove_WithCiphertextOnDisk()
    {
        var dir = TempDir();
        try
        {
            var store = new S3TargetStore(dir, Key());
            var t = store.Add("本地靶", "http://10.0.0.5:9000/", "taops-backup", "us-east-1",
                pathStyle: true, accessKey: "AKIAIOSFODNN7EXAMPLE", secretKey: TestSk);

            Assert.Equal(1, t.Id);
            Assert.Single(store.Load());

            // 落盘文件不含明文凭据
            var onDisk = File.ReadAllText(Path.Combine(dir, "backup", "s3_targets.json"));
            Assert.DoesNotContain("AKIAIOSFODNN7EXAMPLE", onDisk);
            Assert.DoesNotContain(TestSk, onDisk);

            // Unseal 还原明文
            var (ak, sk) = store.Unseal(t);
            Assert.Equal("AKIAIOSFODNN7EXAMPLE", ak);
            Assert.Equal(TestSk, sk);

            // 脱敏指纹
            Assert.Equal("AKIA••••", store.MaskAccessKey(t));

            // 删除
            Assert.True(store.Remove(t.Id));
            Assert.Empty(store.Load());
            Assert.False(store.Remove(t.Id));
        }
        finally { Directory.Delete(dir, recursive: true); }
    }

    [Fact]
    public void Store_AddValidation_RejectsBadInput()
    {
        var store = new S3TargetStore(TempDir(), Key());
        Assert.Throws<ArgumentException>(() => store.Add("", "http://x", "b", "r", true, "ak", "sk"));
        Assert.Throws<ArgumentException>(() => store.Add("n", "not-a-url", "b", "r", true, "ak", "sk"));
        Assert.Throws<ArgumentException>(() => store.Add("n", "ftp://x", "b", "r", true, "ak", "sk"));
        Assert.Throws<ArgumentException>(() => store.Add("n", "http://x", "", "r", true, "ak", "sk"));
        Assert.Throws<ArgumentException>(() => store.Add("n", "http://x", "b", "r", true, "", "sk"));
        Assert.Throws<ArgumentException>(() => store.Add("n", "http://x", "b", "r", true, "ak", ""));
    }

    [Fact]
    public void Store_MaskAccessKey_DecryptFailureFallsBackToMask()
    {
        var store = new S3TargetStore(TempDir(), Key());
        var t = store.Add("n", "http://10.0.0.5:9000", "b", "us-east-1", true, "AKIDEXAMPLE", TestSk);
        // 用另一把密钥的 store 读同一目标 → 解密失败回退全掩码，不抛异常不泄明文
        var other = new S3TargetStore(TempDir(), Key());
        Assert.Equal("••••", other.MaskAccessKey(t));
    }
}
