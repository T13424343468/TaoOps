// FR-B8-1 90 天保留真测工具（老板令 2026-12-04「马上测」）：
// tick 模式——每日真实时钟写入一个采样点，产品 TrendStore 自身的 PruneIfNeeded
// 以真实时间执行 90 天保留清理；verify 模式——首 tick 满 90 天后核验：
//   ①真实时间确已流逝 ≥90 天（meta 日历账）；
//   ②库中不存在超过保留期的样本（产品清理真实生效）；
//   ③保留期内样本仍在（未误删）。
// 状态（SQLite + meta 日志）随专用分支每日提交，真时效不造假。
using System.Text.Json;
using TaoOps.Server.Services;

var mode = args.Length > 0 ? args[0] : "tick";
var dir = args.Length > 1 ? args[1] : ".";
Directory.CreateDirectory(dir);
var dbPath = Path.Combine(dir, "trend90d.db");
var metaPath = Path.Combine(dir, "meta.jsonl");
const string probeNode = "retention-90d-probe";
const int retentionDays = TrendStore.DefaultRetentionDays;

if (mode == "tick")
{
    using var store = new TrendStore(dbPath, retentionDays);
    var now = DateTimeOffset.UtcNow;
    store.Add(probeNode, new MetricsStore.MetricPoint(
        now.ToUnixTimeMilliseconds(), CpuUsedPct: 1.0 + (now.Minute % 10),
        MemTotalKB: 1_000_000, MemUsedKB: 100_000,
        DiskReadBps: 0, DiskWriteBps: 0, NetRxTotal: 0, NetTxTotal: 0));
    File.AppendAllText(metaPath, JsonSerializer.Serialize(new { ts = now.ToUnixTimeMilliseconds(), utc = now.ToString("o"), op = "tick" }) + "\n");
    Console.WriteLine($"TICK-OK {now:O}");
    return 0;
}

if (mode == "verify")
{
    var now = DateTimeOffset.UtcNow;
    var cutoff = now.ToUnixTimeMilliseconds() - (long)retentionDays * 24 * 3600 * 1000;
    // ① 真实时间账：首 tick 距今须 ≥ 90 天，防提前空跑假绿。
    var ticks = File.ReadAllLines(metaPath).Select(l => JsonSerializer.Deserialize<JsonElement>(l)).ToList();
    var firstTs = ticks.First().GetProperty("ts").GetInt64();
    var elapsedDays = (now.ToUnixTimeMilliseconds() - firstTs) / (double)(24 * 3600 * 1000);
    if (elapsedDays < retentionDays)
    {
        Console.WriteLine($"VERIFY-FAIL: elapsed {elapsedDays:F2}d < {retentionDays}d (real time not yet elapsed; refusing fake-green)");
        return 1;
    }
    // ②③ 产品库核验：超期样本必须已被产品清理，保留期内样本必须在。
    using var store = new TrendStore(dbPath, retentionDays);
    var all = store.Query(probeNode, TrendStore.CurveKeys[0], 0, long.MaxValue, TrendStore.Agg.Raw);
    var stale = all.Where(p => p.Ts < cutoff).ToList();
    var fresh = all.Where(p => p.Ts >= cutoff).ToList();
    if (stale.Count != 0)
    {
        Console.WriteLine($"VERIFY-FAIL: {stale.Count} samples older than {retentionDays}d survived (retention leak), oldest={stale.Min(p => p.Ts)}");
        return 1;
    }
    if (fresh.Count == 0)
    {
        Console.WriteLine("VERIFY-FAIL: no in-retention samples found (data unexpectedly lost)");
        return 1;
    }
    Console.WriteLine($"VERIFY-OK elapsed={elapsedDays:F2}d in_retention={fresh.Count} stale=0 ticks={ticks.Count}");
    return 0;
}

Console.WriteLine($"unknown mode: {mode} (use tick|verify)");
return 2;
