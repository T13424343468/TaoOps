using System.IO;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// 证书自动部署（B6-2，CertDeployService）：把签发产物（fullchain PEM + 私钥 PEM）
/// 部署到目标目录（站点/面板证书路径）。口径参照 site 模块：备份 → 写入 → 校验 →
/// 失败回滚，绝不留下半写状态。部署目标校验：目录必须已存在（不盲目建站点目录）、
/// 证书必须可解析且私钥与证书匹配。
/// </summary>
public sealed class CertDeployService
{
    public const string CertFileName = "fullchain.pem";
    public const string KeyFileName = "privkey.pem";

    /// <summary>部署结果（供端点回显与订单记录）。</summary>
    public sealed record DeployResult(bool Success, string CertPath, string KeyPath, string? BackupDir, string? Error);

    /// <summary>
    /// 部署证书到目标目录。任何一步失败都保证目标目录回到部署前状态（回滚）。
    /// </summary>
    public DeployResult Deploy(string certPem, string keyPem, string targetDir)
    {
        // 1. 部署目标校验：绝对路径 + 已存在目录。
        if (string.IsNullOrWhiteSpace(targetDir) || !Path.IsPathRooted(targetDir))
            return new DeployResult(false, "", "", null, "部署目标必须是绝对路径。");
        if (!Directory.Exists(targetDir))
            return new DeployResult(false, "", "", null, $"部署目标目录不存在：{targetDir}");

        // 2. 产物校验：证书可解析、私钥可加载且与证书匹配。
        try
        {
            using var cert = X509CertificateLoader.LoadCertificate(EncodingToBytes(certPem));
            using var rsa = RSA.Create();
            rsa.ImportFromPem(keyPem);
            if (!CertMatchesKey(cert, rsa))
                return new DeployResult(false, "", "", null, "私钥与证书不匹配，拒绝部署。");
        }
        catch (Exception ex) when (ex is CryptographicException or ArgumentException or System.Formats.Asn1.AsnContentException)
        {
            return new DeployResult(false, "", "", null, $"证书或私钥解析失败：{ex.Message}");
        }

        var certPath = Path.Combine(targetDir, CertFileName);
        var keyPath = Path.Combine(targetDir, KeyFileName);

        // 3. 备份既有文件（无既有文件则无备份）。
        var backupDir = (string?)null;
        var hadCert = File.Exists(certPath);
        var hadKey = File.Exists(keyPath);
        if (hadCert || hadKey)
        {
            backupDir = Path.Combine(targetDir, $".taoops-backup-{DateTimeOffset.UtcNow:yyyyMMddHHmmss}");
            Directory.CreateDirectory(backupDir);
            if (hadCert) File.Copy(certPath, Path.Combine(backupDir, CertFileName), overwrite: true);
            if (hadKey) File.Copy(keyPath, Path.Combine(backupDir, KeyFileName), overwrite: true);
        }

        // 4. 写入（先临时文件再替换，避免半写）。
        try
        {
            WriteAtomic(certPath, certPem);
            WriteAtomic(keyPath, keyPem);
        }
        catch (Exception ex)
        {
            // 5. 写入失败：回滚（恢复备份或删除新文件），绝不留下半写状态。
            Rollback(certPath, keyPath, backupDir, hadCert, hadKey);
            return new DeployResult(false, certPath, keyPath, backupDir, $"写入失败已回滚：{ex.Message}");
        }

        // 6. 落盘校验：重新解析证书与私钥，失败即回滚。
        try
        {
            using var verifyCert = X509CertificateLoader.LoadCertificate(EncodingToBytes(File.ReadAllText(certPath)));
            using var verifyKey = RSA.Create();
            verifyKey.ImportFromPem(File.ReadAllText(keyPath));
            if (!CertMatchesKey(verifyCert, verifyKey))
                throw new InvalidOperationException("落盘后私钥与证书不匹配。");
        }
        catch (Exception ex)
        {
            Rollback(certPath, keyPath, backupDir, hadCert, hadKey);
            return new DeployResult(false, certPath, keyPath, backupDir, $"落盘校验失败已回滚：{ex.Message}");
        }

        return new DeployResult(true, certPath, keyPath, backupDir, null);
    }

    private static void Rollback(string certPath, string keyPath, string? backupDir, bool hadCert, bool hadKey)
    {
        try
        {
            if (backupDir is not null)
            {
                if (hadCert) File.Copy(Path.Combine(backupDir, CertFileName), certPath, overwrite: true);
                else if (File.Exists(certPath)) File.Delete(certPath);
                if (hadKey) File.Copy(Path.Combine(backupDir, KeyFileName), keyPath, overwrite: true);
                else if (File.Exists(keyPath)) File.Delete(keyPath);
            }
            else
            {
                if (File.Exists(certPath)) File.Delete(certPath);
                if (File.Exists(keyPath)) File.Delete(keyPath);
            }
        }
        catch (IOException)
        {
            // 回滚自身失败：目标已处于备份目录可恢复状态，交由人工对账（不抛裸异常掩盖原始错误）。
        }
    }

    private static void WriteAtomic(string path, string content)
    {
        var tmp = path + ".tmp";
        File.WriteAllText(tmp, content);
        if (OperatingSystem.IsLinux() || OperatingSystem.IsMacOS())
            File.SetUnixFileMode(tmp, UnixFileMode.UserRead | UnixFileMode.UserWrite);
        File.Move(tmp, path, overwrite: true);
    }

    private static byte[] EncodingToBytes(string pem) => System.Text.Encoding.UTF8.GetBytes(pem);

    /// <summary>证书公钥与 RSA 私钥是否匹配（模数比对）。</summary>
    private static bool CertMatchesKey(X509Certificate2 cert, RSA key)
    {
        var certKey = cert.GetRSAPublicKey();
        if (certKey is null) return false;
        return certKey.ExportParameters(false).Modulus!
            .SequenceEqual(key.ExportParameters(false).Modulus!);
    }
}
