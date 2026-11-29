using System.IO;
using System.Text.Json;
using TaoOps.Server.Security;

namespace TaoOps.Server.Services.S3Backup;

/// <summary>
/// S3 备份目标存储（B2-4①）：JSON 真源落 dataDir/backup/s3_targets.json，
/// tmp+move 原子替换（口径同 WafRuleStore）。AK/SK 经 <see cref="SecretCipher"/>
/// AES-256-GCM 密文落盘，失败路径零明文；列表/详情接口只回脱敏指纹。
/// </summary>
public sealed class S3TargetStore
{
    public sealed record S3Target
    {
        public int Id { get; init; }
        public string Name { get; init; } = "";
        public string Endpoint { get; init; } = "";
        public string Bucket { get; init; } = "";
        public string Region { get; init; } = "us-east-1";
        public bool PathStyle { get; init; } = true;
        public byte[] AkEnc { get; init; } = [];
        public byte[] SkEnc { get; init; } = [];
        public long CreatedAt { get; init; }
    }

    private sealed class TargetFile
    {
        public int NextId { get; set; } = 1;
        public List<S3Target> Targets { get; set; } = [];
    }

    private static readonly JsonSerializerOptions JsonOpts = new() { WriteIndented = true };

    private readonly string _filePath;
    private readonly byte[] _key;
    private readonly object _lock = new();

    public S3TargetStore(string dataDir, byte[] secretKey)
    {
        var dir = Path.Combine(dataDir, "backup");
        Directory.CreateDirectory(dir);
        _filePath = Path.Combine(dir, "s3_targets.json");
        _key = secretKey;
    }

    public string FilePath => _filePath;

    /// <summary>读取全部目标（凭据保持密文，调用方需明文时经 Unseal）；损坏文件按空集容错。</summary>
    public List<S3Target> Load()
    {
        lock (_lock)
        {
            if (!File.Exists(_filePath)) return [];
            return ReadFileLocked().Targets;
        }
    }

    /// <summary>新增目标；AK/SK 现场加密落盘。</summary>
    public S3Target Add(string name, string endpoint, string bucket, string region,
        bool pathStyle, string accessKey, string secretKey)
    {
        Validate(name, endpoint, bucket, accessKey, secretKey);
        lock (_lock)
        {
            var file = ReadFileLocked();
            var target = new S3Target
            {
                Id = file.NextId++,
                Name = name.Trim(),
                Endpoint = endpoint.Trim().TrimEnd('/'),
                Bucket = bucket.Trim(),
                Region = string.IsNullOrWhiteSpace(region) ? "us-east-1" : region.Trim(),
                PathStyle = pathStyle,
                AkEnc = SecretCipher.EncryptString(_key, accessKey),
                SkEnc = SecretCipher.EncryptString(_key, secretKey),
                CreatedAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds(),
            };
            file.Targets.Add(target);
            SaveFileLocked(file);
            return target;
        }
    }

    public bool Remove(int id)
    {
        lock (_lock)
        {
            var file = ReadFileLocked();
            var removed = file.Targets.RemoveAll(t => t.Id == id) > 0;
            if (removed) SaveFileLocked(file);
            return removed;
        }
    }

    /// <summary>解出目标明文凭据（仅备份执行链路可调；接口层禁止直出）。</summary>
    public (string AccessKey, string SecretKey) Unseal(S3Target target) =>
        (SecretCipher.DecryptString(_key, target.AkEnc),
         SecretCipher.DecryptString(_key, target.SkEnc));

    /// <summary>脱敏指纹：AK 首四位 + 掩码，供列表展示与对账；解密失败回退全掩码。</summary>
    public string MaskAccessKey(S3Target target)
    {
        try
        {
            var ak = SecretCipher.DecryptString(_key, target.AkEnc);
            return ak.Length <= 4 ? "••••" : ak[..4] + "••••";
        }
        catch (System.Security.Cryptography.CryptographicException)
        {
            return "••••";
        }
    }

    private TargetFile ReadFileLocked()
    {
        if (!File.Exists(_filePath)) return new TargetFile();
        try
        {
            return JsonSerializer.Deserialize<TargetFile>(File.ReadAllText(_filePath), JsonOpts) ?? new TargetFile();
        }
        catch (System.Text.Json.JsonException)
        {
            // 损坏文件按空集容错（口径同 KubeClusterStore 三态）：不抛裸异常，下次保存即重建。
            return new TargetFile();
        }
    }

    private void SaveFileLocked(TargetFile file)
    {
        var tmp = _filePath + ".tmp";
        File.WriteAllText(tmp, JsonSerializer.Serialize(file, JsonOpts));
        File.Move(tmp, _filePath, overwrite: true);
    }

    private static void Validate(string name, string endpoint, string bucket,
        string accessKey, string secretKey)
    {
        if (string.IsNullOrWhiteSpace(name)) throw new ArgumentException("目标名称不能为空。");
        if (!Uri.TryCreate(endpoint, UriKind.Absolute, out var uri) ||
            (uri.Scheme != "http" && uri.Scheme != "https"))
            throw new ArgumentException("端点必须是合法的 http(s) 地址。");
        if (string.IsNullOrWhiteSpace(bucket)) throw new ArgumentException("桶名不能为空。");
        if (string.IsNullOrWhiteSpace(accessKey)) throw new ArgumentException("AccessKey 不能为空。");
        if (string.IsNullOrWhiteSpace(secretKey)) throw new ArgumentException("SecretKey 不能为空。");
    }
}
