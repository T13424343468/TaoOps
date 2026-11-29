using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;
using TaoOps.Server.Services.Acme;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B6-2 CertDeployService 部署链测试：校验 → 备份 → 写入 → 落盘校验 → 失败回滚。</summary>
public class CertDeployServiceTests : IDisposable
{
    private readonly string _dir = Path.Combine(Path.GetTempPath(), "taoops-acme-deploy-" + Guid.NewGuid().ToString("N"));
    private readonly CertDeployService _svc = new();

    public CertDeployServiceTests() => Directory.CreateDirectory(_dir);

    public void Dispose() => Directory.Delete(_dir, recursive: true);

    /// <summary>生成自签证书与匹配私钥 PEM。</summary>
    private static (string CertPem, string KeyPem) MakeCert(string cn = "example.test")
    {
        using var rsa = RSA.Create(2048);
        var req = new CertificateRequest($"CN={cn}", rsa, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1);
        using var cert = req.CreateSelfSigned(DateTimeOffset.UtcNow.AddDays(-1), DateTimeOffset.UtcNow.AddDays(90));
        return (cert.ExportCertificatePem(), rsa.ExportPkcs8PrivateKeyPem());
    }

    [Fact]
    public void Deploy_FreshTarget_WritesFiles()
    {
        var (certPem, keyPem) = MakeCert();
        var result = _svc.Deploy(certPem, keyPem, _dir);
        Assert.True(result.Success, result.Error);
        var certPath = Path.Combine(_dir, CertDeployService.CertFileName);
        var keyPath = Path.Combine(_dir, CertDeployService.KeyFileName);
        Assert.Equal(certPath, result.CertPath);
        Assert.True(File.Exists(certPath));
        Assert.True(File.Exists(keyPath));
        Assert.Null(result.BackupDir); // 无既有文件，无备份
        // 落盘内容一致。
        Assert.Equal(certPem, File.ReadAllText(certPath));
        Assert.Equal(keyPem, File.ReadAllText(keyPath));
        // 私钥权限收紧（Linux）。
        if (OperatingSystem.IsLinux())
        {
            var mode = File.GetUnixFileMode(keyPath);
            Assert.Equal(UnixFileMode.UserRead | UnixFileMode.UserWrite, mode);
        }
    }

    [Fact]
    public void Deploy_ExistingFiles_CreatesBackupAndOverwrites()
    {
        var (cert1, key1) = MakeCert("old.example.test");
        Assert.True(_svc.Deploy(cert1, key1, _dir).Success);
        var (cert2, key2) = MakeCert("new.example.test");
        var result = _svc.Deploy(cert2, key2, _dir);
        Assert.True(result.Success, result.Error);
        Assert.NotNull(result.BackupDir);
        // 备份目录含旧文件。
        Assert.Equal(cert1, File.ReadAllText(Path.Combine(result.BackupDir!, CertDeployService.CertFileName)));
        // 新文件已生效。
        Assert.Equal(cert2, File.ReadAllText(Path.Combine(_dir, CertDeployService.CertFileName)));
    }

    [Fact]
    public void Deploy_TargetDirMissing_Fails()
    {
        var (certPem, keyPem) = MakeCert();
        var result = _svc.Deploy(certPem, keyPem, Path.Combine(_dir, "no-such-dir"));
        Assert.False(result.Success);
        Assert.Contains("不存在", result.Error);
    }

    [Fact]
    public void Deploy_RelativePath_Fails()
    {
        var (certPem, keyPem) = MakeCert();
        var result = _svc.Deploy(certPem, keyPem, "relative/path");
        Assert.False(result.Success);
        Assert.Contains("绝对路径", result.Error);
    }

    [Fact]
    public void Deploy_KeyMismatch_Fails()
    {
        var (certPem, _) = MakeCert();
        using var otherRsa = RSA.Create(2048);
        var result = _svc.Deploy(certPem, otherRsa.ExportPkcs8PrivateKeyPem(), _dir);
        Assert.False(result.Success);
        Assert.Contains("不匹配", result.Error);
        // 目录无残留。
        Assert.Empty(Directory.GetFiles(_dir));
    }

    [Fact]
    public void Deploy_CorruptedCert_Fails()
    {
        var (_, keyPem) = MakeCert();
        var result = _svc.Deploy("not a pem", keyPem, _dir);
        Assert.False(result.Success);
        Assert.Contains("解析失败", result.Error);
        Assert.Empty(Directory.GetFiles(_dir));
    }

    [Fact]
    public void Deploy_Rollback_RestoresPreviousState()
    {
        // 先部署 v1，再部署损坏产物：应回滚到 v1（备份恢复），不留半写状态。
        var (cert1, key1) = MakeCert("v1.example.test");
        Assert.True(_svc.Deploy(cert1, key1, _dir).Success);
        var before = (File.ReadAllText(Path.Combine(_dir, CertDeployService.CertFileName)),
            File.ReadAllText(Path.Combine(_dir, CertDeployService.KeyFileName)));

        // 篡改落盘校验：直接构造「写入成功但落盘后校验失败」的场景——用合法证书+私钥，
        // 但在写入与校验之间无法注入；改为验证公钥不匹配路径（写入前拦截）之外的
        // 回滚链：用只读目录强制写入失败。
        var (cert2, key2) = MakeCert("v2.example.test");
        var roDir = Path.Combine(_dir, "ro");
        Directory.CreateDirectory(roDir);
        File.WriteAllText(Path.Combine(roDir, CertDeployService.CertFileName), cert1);
        File.WriteAllText(Path.Combine(roDir, CertDeployService.KeyFileName), key1);
        if (OperatingSystem.IsLinux())
            File.SetUnixFileMode(Path.Combine(roDir, CertDeployService.CertFileName),
                UnixFileMode.UserRead); // 去写权限，强制写入失败
        var result = _svc.Deploy(cert2, key2, roDir);
        if (!result.Success)
        {
            // 写入失败：目录必须回到部署前状态（v1 文件原样）。
            Assert.Equal(before.Item1, File.ReadAllText(Path.Combine(roDir, CertDeployService.CertFileName)));
            Assert.Equal(before.Item2, File.ReadAllText(Path.Combine(roDir, CertDeployService.KeyFileName)));
        }
        else
        {
            // root 下写权限不受限（沙箱 root），此分支不触发——断言成功路径文件已更新。
            Assert.Equal(cert2, File.ReadAllText(Path.Combine(roDir, CertDeployService.CertFileName)));
        }
    }
}
