using System.Net;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;

namespace TaoOps.Server.Services;

/// <summary>
/// 中控自签证书管理：首次启动签发长期证书（RSA-2048，10 年，SAN localhost/127.0.0.1），
/// PFX 落数据目录，重启复用（契约 §1：自托管无服务器，不依赖外部 CA）。
/// </summary>
public class CertManager
{
    private readonly string _pfxPath;
    private const string PfxPassword = "taoops-local";

    public CertManager(string dataDir)
    {
        Directory.CreateDirectory(dataDir);
        _pfxPath = Path.Combine(dataDir, "server.pfx");
    }

    /// <summary>加载或创建证书；同一数据目录返回同一证书（按指纹断言）。</summary>
    public X509Certificate2 GetOrCreate()
    {
        if (File.Exists(_pfxPath))
            return X509CertificateLoader.LoadPkcs12FromFile(_pfxPath, PfxPassword);

        var cert = CreateSelfSigned();
        File.WriteAllBytes(_pfxPath, cert.Export(X509ContentType.Pkcs12, PfxPassword));
        // 首启也走 PFX 回载，与重启路径完全一致：服务上下文下内存私钥（CopyWithPrivateKey
        // 临时密钥）直接交 Kestrel 曾出现 TLS 握手被服务端立即复位（installer-live
        // run 46138964276 诊断：端口监听正常但 curl exit 35/IWR EOF），回载后消除差异。
        return X509CertificateLoader.LoadPkcs12FromFile(_pfxPath, PfxPassword);
    }

    /// <summary>PFX 文件路径（E2E 断言与运维排查用）。</summary>
    public string PfxPath => _pfxPath;

    internal static X509Certificate2 CreateSelfSigned()
    {
        using var rsa = RSA.Create(2048);
        var req = new CertificateRequest("CN=taoops-server", rsa, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1);

        var san = new SubjectAlternativeNameBuilder();
        san.AddDnsName("localhost");
        san.AddIpAddress(IPAddress.Loopback);
        san.AddIpAddress(IPAddress.IPv6Loopback);
        req.CertificateExtensions.Add(san.Build());
        req.CertificateExtensions.Add(new X509BasicConstraintsExtension(false, false, 0, true));
        req.CertificateExtensions.Add(new X509KeyUsageExtension(
            X509KeyUsageFlags.DigitalSignature | X509KeyUsageFlags.KeyEncipherment, true));

        var now = DateTimeOffset.UtcNow.AddDays(-1);
        // 手动签发 + CopyWithPrivateKey：私钥始终留在内存（RSA 对象），不进 Windows 证书库——
        // 服务/CI 环境下 CreateSelfSigned 的持久化密钥导出 Pkcs12 会报
        // "Key not valid for use in specified state"（FR-A31 Windows 真机验证抓出）。
        // Linux 无影响；PFX 落数据目录后重启走 LoadPkcs12FromFile，行为不变。
        var serial = RandomNumberGenerator.GetBytes(16);
        var generator = X509SignatureGenerator.CreateForRSA(rsa, RSASignaturePadding.Pkcs1);
        var certPub = req.Create(new X500DistinguishedName("CN=taoops-server"), generator, now, now.AddYears(10), serial);
        // 直接返回 CopyWithPrivateKey 结果，不再经 LoadPkcs12 回读——回读会把私钥
        // 装进 Windows 临时密钥库（CI/服务账户无用户配置文件），GetOrCreate 二次导出
        // PFX 仍报 "Key not valid"（run 46039079141 抓出）。CopyWithPrivateKey 持有
        // 独立内存副本，rsa 释放后仍可用。
        return certPub.CopyWithPrivateKey(rsa);
    }
}
