using System.IO;
using System.Text.Json;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// ACME 订单存储（B6-1）：JSON 真源落 dataDir/acme/orders.json，tmp+move 原子替换。
/// 状态机 pending→ready→processing→valid；任一非终态可转 invalid（失败/过期），
/// 非法流转抛 InvalidOperationException（单一正源，端点与测试共用）。
/// </summary>
public sealed class AcmeOrderStore
{
    /// <summary>订单状态机合法流转。</summary>
    public static readonly IReadOnlyDictionary<string, IReadOnlyList<string>> Transitions =
        new Dictionary<string, IReadOnlyList<string>>
        {
            ["pending"] = ["ready", "invalid"],
            ["ready"] = ["processing", "invalid"],
            ["processing"] = ["valid", "invalid"],
            ["valid"] = [],
            ["invalid"] = [],
        };

    public sealed record AcmeOrder
    {
        public int Id { get; init; }
        public string Domain { get; init; } = "";
        public string Status { get; init; } = "pending";
        public int ProviderId { get; init; }
        public string Email { get; init; } = "";
        /// <summary>ACME 服务器订单地址（poll/finalize 用）。</summary>
        public string OrderUrl { get; init; } = "";
        public string AuthzUrl { get; init; } = "";
        public string ChallengeUrl { get; init; } = "";
        public string ChallengeToken { get; init; } = "";
        /// <summary>DNS-01 记录名（_acme-challenge.&lt;domain&gt;）与值。</summary>
        public string DnsRecordName { get; init; } = "";
        public string DnsRecordValue { get; init; } = "";
        /// <summary>签发产物（fullchain PEM / 私钥 PEM 路径，落 dataDir/acme/certs/&lt;id&gt;/）。</summary>
        public string CertPath { get; init; } = "";
        public string KeyPath { get; init; } = "";
        /// <summary>B6-2 自动部署开关与目标目录（PUT /api/certs/{id}/autodeploy）。</summary>
        public bool AutodeployEnabled { get; init; }
        public string DeployTargetDir { get; init; } = "";
        public string? LastDeployResult { get; init; }
        public string? Error { get; init; }
        public long CreatedAt { get; init; }
        public long UpdatedAt { get; init; }
    }

    private sealed class OrderFile
    {
        public int NextId { get; set; } = 1;
        public List<AcmeOrder> Orders { get; set; } = [];
    }

    private static readonly JsonSerializerOptions JsonOpts = new() { WriteIndented = true };

    private readonly string _filePath;
    private readonly object _lock = new();

    public AcmeOrderStore(string dataDir)
    {
        var dir = Path.Combine(dataDir, "acme");
        Directory.CreateDirectory(dir);
        _filePath = Path.Combine(dir, "orders.json");
    }

    public string FilePath => _filePath;

    public List<AcmeOrder> Load()
    {
        lock (_lock)
        {
            if (!File.Exists(_filePath)) return [];
            return ReadFileLocked().Orders;
        }
    }

    public AcmeOrder? Get(int id)
    {
        lock (_lock)
        {
            if (!File.Exists(_filePath)) return null;
            return ReadFileLocked().Orders.FirstOrDefault(o => o.Id == id);
        }
    }

    /// <summary>新增订单（初始 pending）。</summary>
    public AcmeOrder Add(AcmeOrder order)
    {
        lock (_lock)
        {
            var file = ReadFileLocked();
            var created = order with
            {
                Id = file.NextId++,
                Status = "pending",
                CreatedAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds(),
                UpdatedAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds(),
            };
            file.Orders.Add(created);
            SaveFileLocked(file);
            return created;
        }
    }

    /// <summary>按状态机更新订单；fromStatus 不匹配时抛 InvalidOperationException（防乱序写坏）。</summary>
    public AcmeOrder Update(int id, string expectedFromStatus, AcmeOrder patch)
    {
        lock (_lock)
        {
            var file = ReadFileLocked();
            var idx = file.Orders.FindIndex(o => o.Id == id);
            if (idx < 0) throw new InvalidOperationException($"订单 {id} 不存在。");
            var current = file.Orders[idx];
            if (current.Status != expectedFromStatus)
                throw new InvalidOperationException(
                    $"订单 {id} 状态机流转非法：期望 {expectedFromStatus}，实际 {current.Status}。");
            if (!Transitions[current.Status].Contains(patch.Status))
                throw new InvalidOperationException(
                    $"订单 {id} 状态机流转非法：{current.Status} → {patch.Status} 不允许。");
            var updated = patch with
            {
                Id = current.Id,
                Status = patch.Status,
                CreatedAt = current.CreatedAt,
                UpdatedAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds(),
            };
            file.Orders[idx] = updated;
            SaveFileLocked(file);
            return updated;
        }
    }

    /// <summary>更新自动部署配置（不校验状态机：valid 订单可随时改开关/目标）。</summary>
    public AcmeOrder? UpdateAutodeploy(int id, bool enabled, string targetDir, string? lastDeployResult = null)
    {
        lock (_lock)
        {
            var file = ReadFileLocked();
            var idx = file.Orders.FindIndex(o => o.Id == id);
            if (idx < 0) return null;
            var current = file.Orders[idx];
            var updated = current with
            {
                AutodeployEnabled = enabled,
                DeployTargetDir = targetDir,
                LastDeployResult = lastDeployResult ?? current.LastDeployResult,
                UpdatedAt = DateTimeOffset.UtcNow.ToUnixTimeSeconds(),
            };
            file.Orders[idx] = updated;
            SaveFileLocked(file);
            return updated;
        }
    }

    private OrderFile ReadFileLocked()
    {
        if (!File.Exists(_filePath)) return new OrderFile();
        try
        {
            return JsonSerializer.Deserialize<OrderFile>(File.ReadAllText(_filePath), JsonOpts) ?? new OrderFile();
        }
        catch (JsonException)
        {
            // 损坏文件按空集容错（口径同 S3TargetStore）：不抛裸异常，下次保存即重建。
            return new OrderFile();
        }
    }

    private void SaveFileLocked(OrderFile file)
    {
        var tmp = _filePath + ".tmp";
        File.WriteAllText(tmp, JsonSerializer.Serialize(file, JsonOpts));
        File.Move(tmp, _filePath, overwrite: true);
    }
}
