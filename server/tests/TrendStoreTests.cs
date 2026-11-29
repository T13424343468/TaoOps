using Microsoft.Extensions.Logging.Abstractions;
using TaoOps.Server.Services;
using Xunit;
using static TaoOps.Server.Services.TrendStore;

namespace TaoOps.Server.Tests;

public class TrendStoreTests
{
    // 保留策略按真实时钟清理 90 天前数据，测试时间戳取 2026-11-29 前后（当前时代）
    private static readonly long DayStart = new DateTimeOffset(2026, 11, 29, 0, 0, 0, TimeSpan.Zero).ToUnixTimeMilliseconds();

    private static MetricsStore.MetricPoint P(long ts, double cpu = 10, ulong memUsed = 500, ulong memTotal = 1000,
        ulong dr = 100, ulong dw = 200, ulong nr = 300, ulong nt = 400) =>
        new(ts, cpu, memTotal, memUsed, dr, dw, nr, nt);

    [Fact]
    public void Add_Query_Raw_PersistsAcrossReopen()
    {
        var path = Path.Combine(Path.GetTempPath(), Path.GetRandomFileName() + ".db");
        try
        {
            using (var store = new TrendStore(path))
            {
                store.Add("n1", P(DayStart + 1000, cpu: 42.5), load1: 1.25);
            } // dispose closes write conn
            using (var reopened = new TrendStore(path))
            {
                var pts = reopened.Query("n1", "cpu", 0, long.MaxValue, Agg.Raw);
                Assert.Single(pts);
                Assert.Equal(42.5, pts[0].Avg);
                var load = reopened.Query("n1", "load", 0, long.MaxValue, Agg.Raw);
                Assert.Equal(1.25, load[0].Avg);
            }
        }
        finally { File.Delete(path); }
    }

    [Fact]
    public void Query_MemCurve_ComputesUsedPct()
    {
        using var store = new TrendStore();
        store.Add("n1", P(DayStart + 1000, memUsed: 500, memTotal: 1000));
        var pts = store.Query("n1", "mem", 0, long.MaxValue, Agg.Raw);
        Assert.Single(pts);
        Assert.Equal(50.0, pts[0].Avg);
    }

    [Fact]
    public void Query_DiskIoNetIo_SumReadWrite()
    {
        using var store = new TrendStore();
        store.Add("n1", P(DayStart + 1000, dr: 100, dw: 200, nr: 300, nt: 400));
        Assert.Equal(300, store.Query("n1", "disk_io", 0, long.MaxValue, Agg.Raw)[0].Avg);
        Assert.Equal(700, store.Query("n1", "net_io", 0, long.MaxValue, Agg.Raw)[0].Avg);
    }

    [Fact]
    public void Query_HourAgg_BucketsAndAggregates()
    {
        using var store = new TrendStore();
        // 同一小时两个点：3600_000ms 桶
        store.Add("n1", P(DayStart + 1_000, cpu: 10));
        store.Add("n1", P(DayStart + 1_800_000, cpu: 30));
        var pts = store.Query("n1", "cpu", 0, long.MaxValue, Agg.Hour);
        Assert.Single(pts);
        Assert.Equal(DayStart, pts[0].Ts); // 桶起点
        Assert.Equal(10, pts[0].Min);
        Assert.Equal(20, pts[0].Avg);
        Assert.Equal(30, pts[0].Max);
    }

    [Fact]
    public void Query_DayAgg_BucketsByUtcDay()
    {
        using var store = new TrendStore();
        store.Add("n1", P(DayStart + 1000, cpu: 5));
        store.Add("n1", P(DayStart + 86_400_000 + 1000, cpu: 15)); // 次日
        var pts = store.Query("n1", "cpu", 0, long.MaxValue, Agg.Day);
        Assert.Equal(2, pts.Count);
        Assert.Equal(DayStart, pts[0].Ts);
        Assert.Equal(DayStart + 86_400_000, pts[1].Ts);
    }

    [Fact]
    public void Query_UnknownKey_Throws()
    {
        using var store = new TrendStore();
        Assert.Throws<ArgumentException>(() => store.Query("n1", "gpu", 0, long.MaxValue, Agg.Raw));
    }

    [Fact]
    public void ParseAgg_ValidAndInvalid()
    {
        Assert.Equal(Agg.Raw, ParseAgg(null));
        Assert.Equal(Agg.Raw, ParseAgg(""));
        Assert.Equal(Agg.Raw, ParseAgg("raw"));
        Assert.Equal(Agg.Raw, ParseAgg("RAW"));
        Assert.Equal(Agg.Hour, ParseAgg("hour"));
        Assert.Equal(Agg.Day, ParseAgg("day"));
        Assert.Throws<ArgumentException>(() => ParseAgg("week"));
    }

    [Fact]
    public void PruneIfNeeded_DeletesOlderThanRetention()
    {
        var now = new DateTimeOffset(2026, 11, 29, 0, 0, 0, TimeSpan.Zero);
        using var store = new TrendStore(retentionDays: 90, now: () => now);
        var cutoff = now.ToUnixTimeMilliseconds() - 90L * 24 * 3600 * 1000;
        store.Add("n1", P(cutoff - 1, cpu: 1));   // 应被清
        store.Add("n1", P(cutoff + 1, cpu: 2));   // 保留
        store.PruneIfNeeded();
        var pts = store.Query("n1", "cpu", 0, long.MaxValue, Agg.Raw);
        Assert.Single(pts);
        Assert.Equal(2, pts[0].Avg);
    }

    [Fact]
    public void PruneIfNeeded_ThrottledWithinOneHour()
    {
        var now = new DateTimeOffset(2026, 11, 29, 0, 0, 0, TimeSpan.Zero);
        var clock = now;
        using var store = new TrendStore(retentionDays: 90, now: () => clock);
        var cutoff = now.ToUnixTimeMilliseconds() - 90L * 24 * 3600 * 1000;
        store.Add("n1", P(cutoff - 5, cpu: 1));
        store.PruneIfNeeded(); // 第一次执行，删除
        Assert.Empty(store.Query("n1", "cpu", 0, long.MaxValue, Agg.Raw));
        store.Add("n1", P(cutoff - 6, cpu: 2)); // 新增过期点
        clock = now.AddMinutes(30); // 1h 内不重跑
        store.PruneIfNeeded();
        Assert.Single(store.Query("n1", "cpu", 0, long.MaxValue, Agg.Raw));
        clock = now.AddHours(2);
        store.PruneIfNeeded();
        Assert.Empty(store.Query("n1", "cpu", 0, long.MaxValue, Agg.Raw));
    }

    [Fact]
    public void DailyReport_SummaryAndAnomalies()
    {
        var day = new DateTimeOffset(2026, 11, 29, 0, 0, 0, TimeSpan.Zero);
        using var store = new TrendStore();
        // n1：CPU 峰值 96 → cpu_peak；n2：内存峰值 96 → mem_peak；n3：仅 10 个样本 → gap
        store.Add("n1", P(day.ToUnixTimeMilliseconds() + 1000, cpu: 96));
        store.Add("n1", P(day.ToUnixTimeMilliseconds() + 2000, cpu: 20));
        store.Add("n2", P(day.ToUnixTimeMilliseconds() + 1000, memUsed: 960, memTotal: 1000));
        for (long i = 0; i < 10; i++) store.Add("n3", P(day.ToUnixTimeMilliseconds() + 1000 + i, cpu: 5));
        var rows = store.DailyReport("2026-11-29");
        Assert.Equal(3, rows.Count);
        Assert.Equal(new[] { "cpu_peak", "gap" }, rows[0].Anomalies); // 2 样本 < 80% → 同时断档
        Assert.Equal(new[] { "mem_peak", "gap" }, rows[1].Anomalies);
        Assert.Equal(new[] { "gap" }, rows[2].Anomalies);
        Assert.Equal(2, rows[0].Samples);
        Assert.Equal(96, rows[0].CpuMax);
    }

    [Fact]
    public void DailyReport_InvalidDate_Throws()
    {
        using var store = new TrendStore();
        Assert.Throws<ArgumentException>(() => store.DailyReport("not-a-date"));
    }

    [Fact]
    public void DailyReport_MemoryStore_EmptyDay()
    {
        using var store = new TrendStore(); // 内存库读路径（owned=false 分支）
        Assert.Empty(store.DailyReport("2026-11-29"));
    }

    [Fact]
    public void NodesWithSamples_DistinctSorted()
    {
        using var store = new TrendStore();
        store.Add("n2", P(DayStart + 1000));
        store.Add("n1", P(DayStart + 2000));
        store.Add("n1", P(DayStart + 3000));
        Assert.Equal(new[] { "n1", "n2" }, store.NodesWithSamples(0, long.MaxValue));
        Assert.Empty(store.NodesWithSamples(DayStart + 5000, long.MaxValue));
    }

    [Fact]
    public void Constructor_InvalidRetention_Throws()
    {
        Assert.Throws<ArgumentOutOfRangeException>(() => new TrendStore(0));
    }
}

public class TrendSamplerWiringTests
{
    [Fact]
    public async Task PollOnce_WritesTrendStore()
    {
        var memStore = new MetricsStore();
        var trends = new TrendStore();
        var polled = new List<string>();
        var sampler = new MetricsSampler(
            bridge: null!,
            nodes: () => new[] { ("n1", true) },
            store: memStore,
            logger: NullLogger<MetricsSampler>.Instance,
            interval: TimeSpan.FromMinutes(1),
            dispatch: (nodeId, args, timeout) =>
            {
                polled.Add(nodeId);
                const string json = """{"cpu_used_pct":55.5,"mem_total_kb":2000,"mem_used_kb":1000,"disk_read_bps":10,"disk_write_bps":20,"net_rx_total":30,"net_tx_total":40,"load1":0.75}""";
                return Task.FromResult(new NodeCommandBridge.CommandOutcome(0, json, "req"));
            },
            trends: trends);
        await sampler.PollOnce();
        Assert.Single(polled);
        var pts = trends.Query("n1", "cpu", 0, long.MaxValue, Agg.Raw);
        Assert.Single(pts);
        Assert.Equal(55.5, pts[0].Avg);
        Assert.Equal(0.75, trends.Query("n1", "load", 0, long.MaxValue, Agg.Raw)[0].Avg);
        // 内存实时缓冲照旧双写
        Assert.Single(memStore.Query("n1"));
    }

    [Fact]
    public async Task PollOnce_WithoutTrends_DoesNotThrow()
    {
        var memStore = new MetricsStore();
        var sampler = new MetricsSampler(
            bridge: null!,
            nodes: () => new[] { ("n1", true) },
            store: memStore,
            logger: NullLogger<MetricsSampler>.Instance,
            interval: TimeSpan.FromMinutes(1),
            dispatch: (nodeId, args, timeout) =>
                Task.FromResult(new NodeCommandBridge.CommandOutcome(0,
                    """{"cpu_used_pct":1,"mem_total_kb":2,"mem_used_kb":1,"disk_read_bps":0,"disk_write_bps":0,"net_rx_total":0,"net_tx_total":0}""", "req")));
        await sampler.PollOnce(); // trends 未注入（兼容旧构造），不抛
        Assert.Single(memStore.Query("n1"));
    }
}
