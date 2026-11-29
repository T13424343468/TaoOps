using System.Globalization;
using System.Text.Json;
using System.Text.Json.Serialization;
using Microsoft.Data.Sqlite;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-B8-1 历史趋势持久化（SQLite 段表 + 保留策略）：CPU/内存/磁盘 IO/网络 IO/负载五曲线，
/// 采样 60s、保留 retentionDays（默认 90，可配）。与内存 MetricsStore 双写——内存供实时端点，
/// 本存储供历史趋势与日报，重启不丢。线程安全（内部串行写队列 + 读连接池）。
/// </summary>
public sealed class TrendStore : IDisposable
{
    /// <summary>默认保留天数（PRD 口径 90 天，可配）。</summary>
    public const int DefaultRetentionDays = 90;

    private static readonly JsonSerializerOptions JsonOpts = new(JsonSerializerDefaults.Web);

    private readonly string _connectionString;
    private readonly bool _isMemory;
    private readonly int _retentionDays;
    private readonly Func<DateTimeOffset> _now;
    private readonly object _writeLock = new();
    private SqliteConnection? _writeConn;

    /// <summary>趋势曲线键（五曲线）。</summary>
    public static readonly IReadOnlyList<string> CurveKeys = new[]
        { "cpu", "mem", "disk_io", "net_io", "load" };

    public TrendStore(string dbPath, int retentionDays = DefaultRetentionDays,
        Func<DateTimeOffset>? now = null)
    {
        if (retentionDays <= 0) throw new ArgumentOutOfRangeException(nameof(retentionDays));
        _retentionDays = retentionDays;
        _now = now ?? (() => DateTimeOffset.UtcNow);
        _isMemory = dbPath == ":memory:";
        _connectionString = new SqliteConnectionStringBuilder
        {
            DataSource = dbPath,
            Pooling = false, // :memory: 池化会跨实例共享同一库，显式关闭
        }.ToString();
        EnsureSchema();
    }

    /// <summary>便捷构造：内存库（测试用）。</summary>
    public TrendStore(int retentionDays = DefaultRetentionDays, Func<DateTimeOffset>? now = null)
        : this(":memory:", retentionDays, now)
    {
    }

    /// <summary>打开读连接；内存库复用写连接（:memory: 每连接独立库），文件库新开连接。</summary>
    private SqliteConnection OpenRead(out bool owned)
    {
        if (_isMemory)
        {
            owned = false;
            return _writeConn!;
        }
        var conn = new SqliteConnection(_connectionString);
        conn.Open();
        owned = true;
        return conn;
    }

    private void EnsureSchema()
    {
        _writeConn = new SqliteConnection(_connectionString);
        _writeConn.Open();
        using var cmd = _writeConn.CreateCommand();
        cmd.CommandText = """
            CREATE TABLE IF NOT EXISTS trend_samples(
                node_id TEXT NOT NULL,
                ts INTEGER NOT NULL,
                cpu REAL NOT NULL,
                mem_total_kb INTEGER NOT NULL,
                mem_used_kb INTEGER NOT NULL,
                disk_read_bps INTEGER NOT NULL,
                disk_write_bps INTEGER NOT NULL,
                net_rx_total INTEGER NOT NULL,
                net_tx_total INTEGER NOT NULL,
                disk_used_kb INTEGER NOT NULL DEFAULT 0,
                disk_total_kb INTEGER NOT NULL DEFAULT 0,
                load1 REAL NOT NULL DEFAULT 0);
            CREATE INDEX IF NOT EXISTS idx_trend_node_ts ON trend_samples(node_id, ts);
            """;
        cmd.ExecuteNonQuery();
    }

    /// <summary>追加一个采样点（与 MetricsStore.MetricPoint 同构，另带负载 load1）。</summary>
    public void Add(string nodeId, MetricsStore.MetricPoint point, double load1 = 0)
    {
        lock (_writeLock)
        {
            using var cmd = _writeConn!.CreateCommand();
            cmd.CommandText = """
                INSERT INTO trend_samples(node_id, ts, cpu, mem_total_kb, mem_used_kb,
                    disk_read_bps, disk_write_bps, net_rx_total, net_tx_total,
                    disk_used_kb, disk_total_kb, load1)
                VALUES($node, $ts, $cpu, $mt, $mu, $dr, $dw, $nr, $nt, $du, $dt, $load);
                """;
            cmd.Parameters.AddWithValue("$node", nodeId);
            cmd.Parameters.AddWithValue("$ts", point.Ts);
            cmd.Parameters.AddWithValue("$cpu", point.CpuUsedPct);
            cmd.Parameters.AddWithValue("$mt", (long)point.MemTotalKB);
            cmd.Parameters.AddWithValue("$mu", (long)point.MemUsedKB);
            cmd.Parameters.AddWithValue("$dr", (long)point.DiskReadBps);
            cmd.Parameters.AddWithValue("$dw", (long)point.DiskWriteBps);
            cmd.Parameters.AddWithValue("$nr", (long)point.NetRxTotal);
            cmd.Parameters.AddWithValue("$nt", (long)point.NetTxTotal);
            cmd.Parameters.AddWithValue("$du", (long)point.DiskUsedKB);
            cmd.Parameters.AddWithValue("$dt", (long)point.DiskTotalKB);
            cmd.Parameters.AddWithValue("$load", load1);
            cmd.ExecuteNonQuery();
        }
        PruneIfNeeded();
    }

    private long _lastPruneMs;

    /// <summary>保留策略：删除超过 retentionDays 的旧点；每次调用至多执行一次，且间隔 ≥ 1h。</summary>
    internal void PruneIfNeeded()
    {
        var nowMs = _now().ToUnixTimeMilliseconds();
        if (nowMs - _lastPruneMs < TimeSpan.FromHours(1).TotalMilliseconds) return;
        _lastPruneMs = nowMs;
        var cutoff = nowMs - (long)_retentionDays * 24 * 3600 * 1000;
        lock (_writeLock)
        {
            using var cmd = _writeConn!.CreateCommand();
            cmd.CommandText = "DELETE FROM trend_samples WHERE ts < $cutoff;";
            cmd.Parameters.AddWithValue("$cutoff", cutoff);
            cmd.ExecuteNonQuery();
        }
    }

    /// <summary>聚合粒度。</summary>
    public enum Agg { Raw, Hour, Day }

    /// <summary>解析聚合参数（raw|hour|day，缺省 raw；非法值抛 ArgumentException）。</summary>
    public static Agg ParseAgg(string? agg) => agg?.ToLowerInvariant() switch
    {
        null or "" or "raw" => Agg.Raw,
        "hour" => Agg.Hour,
        "day" => Agg.Day,
        _ => throw new ArgumentException($"invalid agg: {agg}"),
    };

    /// <summary>一条趋势曲线点：时间戳（桶起点，Unix 毫秒）+ min/avg/max。</summary>
    public sealed record TrendPoint(long Ts, double Min, double Avg, double Max);

    /// <summary>
    /// 查询某节点某曲线在 [fromMs, toMs) 的趋势点。曲线键：cpu/mem/disk_io/net_io/load。
    /// mem 返回已用内存占比（%），disk_io/net_io 返回读写速率之和（B/s），load 返回 load1。
    /// </summary>
    public IReadOnlyList<TrendPoint> Query(string nodeId, string key, long fromMs, long toMs, Agg agg)
    {
        if (!CurveKeys.Contains(key)) throw new ArgumentException($"unknown curve key: {key}");
        var (expr, bucketSec) = key switch
        {
            "cpu" => ("cpu", 0L),
            "mem" => ("CASE WHEN mem_total_kb <= 0 THEN 0 ELSE 100.0 * mem_used_kb / mem_total_kb END", 0L),
            "disk_io" => ("disk_read_bps + disk_write_bps", 0L),
            "net_io" => ("net_rx_total + net_tx_total", 0L),
            "load" => ("load1", 0L),
            _ => throw new ArgumentException($"unknown curve key: {key}"),
        };
        string tsExpr = agg switch
        {
            Agg.Raw => "ts",
            Agg.Hour => $"(ts / {3600 * 1000L}) * {3600 * 1000L}",
            Agg.Day => $"(ts / {24 * 3600 * 1000L}) * {24 * 3600 * 1000L}",
            _ => "ts",
        };
        var sql = agg == Agg.Raw
            ? $"SELECT ts AS b, {expr} AS v, {expr} AS v2, {expr} AS v3 FROM trend_samples WHERE node_id = $node AND ts >= $from AND ts < $to ORDER BY ts;"
            : $"SELECT {tsExpr} AS b, MIN({expr}) AS v, AVG({expr}) AS v2, MAX({expr}) AS v3 FROM trend_samples WHERE node_id = $node AND ts >= $from AND ts < $to GROUP BY b ORDER BY b;";
        var points = new List<TrendPoint>();
        var conn = OpenRead(out var owned);
        try
        {
            lock (_writeLock)
            {
                using var cmd = conn.CreateCommand();
                cmd.CommandText = sql;
                cmd.Parameters.AddWithValue("$node", nodeId);
                cmd.Parameters.AddWithValue("$from", fromMs);
                cmd.Parameters.AddWithValue("$to", toMs);
                using var reader = cmd.ExecuteReader();
                while (reader.Read())
                {
                    var v = reader.IsDBNull(1) ? 0.0 : reader.GetDouble(1);
                    var avg = reader.IsDBNull(2) ? 0.0 : reader.GetDouble(2);
                    var max = reader.IsDBNull(3) ? 0.0 : reader.GetDouble(3);
                    points.Add(new TrendPoint(reader.GetInt64(0),
                        Math.Round(v, 2), Math.Round(avg, 2), Math.Round(max, 2)));
                }
            }
        }
        finally { if (owned) conn.Dispose(); }
        return points;
    }

    /// <summary>日报一行：某节点某天的汇总与异常标注。</summary>
    public sealed record DailyRow(string NodeId, long DayTs, double CpuAvg, double CpuMax,
        double MemAvg, double MemMax, double DiskIoAvg, double NetIoAvg, double LoadAvg,
        long Samples, IReadOnlyList<string> Anomalies);

    /// <summary>在 [fromMs, toMs) 有采样点的节点 ID（升序）；用于趋势查询缺省全节点。</summary>
    public IReadOnlyList<string> NodesWithSamples(long fromMs, long toMs)
    {
        var ids = new List<string>();
        var conn = OpenRead(out var owned);
        try
        {
            lock (_writeLock)
            {
                using var cmd = conn.CreateCommand();
                cmd.CommandText = "SELECT DISTINCT node_id FROM trend_samples WHERE ts >= $from AND ts < $to ORDER BY node_id;";
                cmd.Parameters.AddWithValue("$from", fromMs);
                cmd.Parameters.AddWithValue("$to", toMs);
                using var reader = cmd.ExecuteReader();
                while (reader.Read()) ids.Add(reader.GetString(0));
            }
        }
        finally { if (owned) conn.Dispose(); }
        return ids;
    }

    /// <summary>
    /// FR-B8-2 日报：date 为 UTC 日期（yyyy-MM-dd）。异常标注口径：
    /// CPU 峰值 ≥ 95%、内存占用峰值 ≥ 95%、采样断档（样本数 &lt; 当日应有点数的 80%）。
    /// </summary>
    public IReadOnlyList<DailyRow> DailyReport(string date)
    {
        if (!DateTime.TryParseExact(date, "yyyy-MM-dd", CultureInfo.InvariantCulture,
                DateTimeStyles.AssumeUniversal | DateTimeStyles.AdjustToUniversal, out var day))
            throw new ArgumentException($"invalid date: {date}");
        var fromMs = new DateTimeOffset(day, TimeSpan.Zero).ToUnixTimeMilliseconds();
        var toMs = fromMs + 24 * 3600 * 1000;
        var rows = new List<DailyRow>();
        var conn = OpenRead(out var owned);
        try
        {
            lock (_writeLock)
            {
                using var cmd = conn.CreateCommand();
                cmd.CommandText = """
                    SELECT node_id,
                        AVG(cpu) AS cpu_avg, MAX(cpu) AS cpu_max,
                        AVG(CASE WHEN mem_total_kb <= 0 THEN 0 ELSE 100.0 * mem_used_kb / mem_total_kb END) AS mem_avg,
                        MAX(CASE WHEN mem_total_kb <= 0 THEN 0 ELSE 100.0 * mem_used_kb / mem_total_kb END) AS mem_max,
                        AVG(disk_read_bps + disk_write_bps) AS disk_avg,
                        AVG(net_rx_total + net_tx_total) AS net_avg,
                        AVG(load1) AS load_avg,
                        COUNT(*) AS samples
                    FROM trend_samples
                    WHERE ts >= $from AND ts < $to
                    GROUP BY node_id ORDER BY node_id;
                    """;
                cmd.Parameters.AddWithValue("$from", fromMs);
                cmd.Parameters.AddWithValue("$to", toMs);
                using var reader = cmd.ExecuteReader();
                while (reader.Read())
                {
                    // 列序：0 node_id, 1 cpu_avg, 2 cpu_max, 3 mem_avg, 4 mem_max,
                    //       5 disk_avg, 6 net_avg, 7 load_avg, 8 samples
                    var cpuMax = reader.GetDouble(2);
                    var memMax = reader.GetDouble(4);
                    var samples = reader.GetInt64(8);
                    var anomalies = new List<string>();
                    if (cpuMax >= 95) anomalies.Add("cpu_peak");
                    if (memMax >= 95) anomalies.Add("mem_peak");
                    // 断档：当日应有点数 = 1440（60s 间隔），低于 80% 视为断档
                    if (samples < 1440 * 0.8) anomalies.Add("gap");
                    rows.Add(new DailyRow(reader.GetString(0), fromMs,
                        Math.Round(reader.GetDouble(1), 2), Math.Round(cpuMax, 2),
                        Math.Round(reader.GetDouble(3), 2), Math.Round(memMax, 2),
                        Math.Round(reader.GetDouble(5), 2), Math.Round(reader.GetDouble(6), 2),
                        Math.Round(reader.GetDouble(7), 2), samples, anomalies));
                }
            }
        }
        finally { if (owned) conn.Dispose(); }
        return rows;
    }

    public void Dispose()
    {
        lock (_writeLock)
        {
            _writeConn?.Dispose();
            _writeConn = null;
        }
    }
}
