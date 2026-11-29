using System.IO;
using System.Text.Json;
using TaoOps.Server.Security;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// DNS 凭据存储（B6-1，契约 /api/acme/dns-providers CRUD）：JSON 真源落
/// dataDir/acme/dns_providers.json，tmp+move 原子替换（口径同 S3TargetStore）。
/// 凭据经 <see cref="SecretCipher"/> AES-256-GCM 密文落盘，失败路径零明文；
/// 列表/详情接口只回脱敏指纹。
/// </summary>
public sealed class DnsProviderStore
{
    /// <summary>支持的 DNS 提供商（B6-1 口径：Cloudflare 官方 API；阿里云/腾讯云 DNS API）。</summary>
    public static readonly IReadOnlyList<string> SupportedProviders = ["cloudflare", "aliyun", "tencent"];

    public sealed record DnsProvider
    {
        public int Id { get; init; }
        public string Name { get; init; } = "";
        /// <summary>cloudflare / aliyun / tencent。</summary>
        public string ProviderType { get; init; } = "";
        public byte[] AkEnc { get; init; } = [];
        public byte[] SkEnc { get; init; } = [];
        public long CreatedAt { get; init; }
    }

    private sealed class ProviderFile
    {
        public int NextId { get; set; } = 1;
        public List<DnsProvider> Providers { get; set; } = [];
    }

    private static readonly JsonSerializerOptions JsonOpts = new() { WriteIndented = true };

    private readonly string _filePath;
    private readonly byte[] _key;
    private readonly object _lock = new();

    public DnsProviderStore(string dataDir, byte[] secretKey)
    {
        var dir = Path.Combine(dataDir, "acme");
        Directory.CreateDirectory(dir);
        _filePath = Path.Combine(dir, "dns_providers.json");
        _key = secretKey;
    }

    public string FilePath => _filePath;

    /// <summary>读取全部凭据（保持密文，调用方需明文时经 Unseal）；损坏文件按空集容错。</summary>
    public List<DnsProvider> Load()
    {
        lock (_lock)
        {
            if (!File.Exists(_filePath)) return [];
            return ReadFileLocked().Providers;
        }
    }

    /// <summary>新增凭据；现场加密落盘。Cloudflare 只需单凭据（token），存 AkEnc。</summary>
    public DnsProvider Add(string name, string providerType, string accessKey, string secretKey)
    {
        Validate(name, providerType, accessKey, secretKey);
        lock (_lock)
        {
            var file = ReadFileLocked();
            var p = new DnsProvider
            {
                Id = file.NextId++,
                Name = name.Trim(),
                ProviderType = providerType.Trim().ToLowerInvariant(),
                AkEnc = SecretCipher.EncryptString(_key, accessKey),
                SkEnc = string.IsNullOrEmpty(secretKey)
                    ? [] : SecretCipher.EncryptString(_key, secretKey),
                CreatedAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds(),
            };
            file.Providers.Add(p);
            SaveFileLocked(file);
            return p;
        }
    }

    public bool Remove(int id)
    {
        lock (_lock)
        {
            var file = ReadFileLocked();
            var removed = file.Providers.RemoveAll(p => p.Id == id) > 0;
            if (removed) SaveFileLocked(file);
            return removed;
        }
    }

    /// <summary>解出明文凭据（仅签发链路可调；接口层禁止直出）。</summary>
    public (string AccessKey, string SecretKey) Unseal(DnsProvider provider) =>
        (SecretCipher.DecryptString(_key, provider.AkEnc),
         provider.SkEnc.Length == 0 ? "" : SecretCipher.DecryptString(_key, provider.SkEnc));

    /// <summary>脱敏指纹：AK 首四位 + 掩码，供列表展示与对账；解密失败回退全掩码。</summary>
    public string MaskAccessKey(DnsProvider provider)
    {
        try
        {
            var ak = SecretCipher.DecryptString(_key, provider.AkEnc);
            return ak.Length <= 4 ? "••••" : ak[..4] + "••••";
        }
        catch (System.Security.Cryptography.CryptographicException)
        {
            return "••••";
        }
    }

    private ProviderFile ReadFileLocked()
    {
        if (!File.Exists(_filePath)) return new ProviderFile();
        try
        {
            return JsonSerializer.Deserialize<ProviderFile>(File.ReadAllText(_filePath), JsonOpts) ?? new ProviderFile();
        }
        catch (System.Text.Json.JsonException)
        {
            // 损坏文件按空集容错（口径同 S3TargetStore）：不抛裸异常，下次保存即重建。
            return new ProviderFile();
        }
    }

    private void SaveFileLocked(ProviderFile file)
    {
        var tmp = _filePath + ".tmp";
        File.WriteAllText(tmp, JsonSerializer.Serialize(file, JsonOpts));
        File.Move(tmp, _filePath, overwrite: true);
    }

    private static void Validate(string name, string providerType, string accessKey, string secretKey)
    {
        if (string.IsNullOrWhiteSpace(name)) throw new ArgumentException("凭据名称不能为空。");
        var pt = providerType.Trim().ToLowerInvariant();
        if (!SupportedProviders.Contains(pt))
            throw new ArgumentException($"不支持的 DNS 提供商：{providerType}（支持 {string.Join("/", SupportedProviders)}）。");
        if (string.IsNullOrWhiteSpace(accessKey)) throw new ArgumentException("凭据（API Token / AccessKey）不能为空。");
        if (pt != "cloudflare" && string.IsNullOrWhiteSpace(secretKey))
            throw new ArgumentException("阿里云/腾讯云需同时提供 SecretKey。");
    }
}
