using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Microsoft.Extensions.DependencyInjection;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B8-1/2 趋势端点实弹：真实 HTTP 全链（真实 SQLite 落盘 → 端点查询 → 日报），
/// 数据经 DI 注入真实 TrendStore（与采样器双写同一路径）。
/// </summary>
public class TrendEndpointLiveFireTests : IClassFixture<TaoOpsWebAppFactory>
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public TrendEndpointLiveFireTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
        _client.DefaultRequestHeaders.Authorization =
            new("Bearer", factory.LoginAdminAsync().Result); // 幂等：账号库为空先引导再登录
    }

    private static long DayStart => new DateTimeOffset(2026, 11, 29, 0, 0, 0, TimeSpan.Zero).ToUnixTimeMilliseconds();

    private TrendStore Seed()
    {
        var trends = _factory.Services.GetRequiredService<TrendStore>();
        var node = NodeId; // 每用例唯一节点，避免共享存储叠加
        trends.Add(node, new MetricsStore.MetricPoint(DayStart + 1000, 42.5, 2000, 1000, 100, 200, 300, 400), 0.75);
        trends.Add(node, new MetricsStore.MetricPoint(DayStart + 2000, 12.5, 2000, 500, 100, 200, 300, 400), 0.25);
        return trends;
    }

    private string NodeId { get; } = "live-" + Guid.NewGuid().ToString("N")[..8];

    [Fact]
    public async Task Trends_Raw_RealHttp()
    {
        Seed();
        var res = await _client.GetAsync($"/api/trends?keys=cpu,mem,load&node={NodeId}&from={DayStart}&to={DayStart + 86400000}&agg=raw");
        Assert.Equal(HttpStatusCode.OK, res.StatusCode);
        var body = await res.Content.ReadAsStringAsync();
        var json = await res.Content.ReadFromJsonAsync<JsonElement>();
        var series = json.GetProperty("nodes").GetProperty(NodeId);
        var cpu = series.GetProperty("cpu");
        Assert.Equal(2, cpu.GetArrayLength());
        Assert.Equal(42.5, cpu[0].GetProperty("avg").GetDouble());
        Assert.Equal(0.75, series.GetProperty("load")[0].GetProperty("avg").GetDouble());
        var mem = series.GetProperty("mem");
        Assert.Equal(50.0, mem[0].GetProperty("avg").GetDouble());
    }

    [Fact]
    public async Task Trends_HourAgg_RealHttp()
    {
        Seed();
        var res = await _client.GetAsync($"/api/trends?keys=cpu&node={NodeId}&from={DayStart}&to={DayStart + 86400000}&agg=hour");
        Assert.Equal(HttpStatusCode.OK, res.StatusCode);
        var json = await res.Content.ReadFromJsonAsync<JsonElement>();
        var cpu = json.GetProperty("nodes").GetProperty(NodeId).GetProperty("cpu");
        Assert.Equal(1, cpu.GetArrayLength());
        Assert.Equal(27.5, cpu[0].GetProperty("avg").GetDouble());
        Assert.Equal(12.5, cpu[0].GetProperty("min").GetDouble());
        Assert.Equal(42.5, cpu[0].GetProperty("max").GetDouble());
    }

    [Fact]
    public async Task Trends_UnknownKey_Returns400()
    {
        var res = await _client.GetAsync("/api/trends?keys=gpu");
        Assert.Equal(HttpStatusCode.BadRequest, res.StatusCode);
    }

    [Fact]
    public async Task Trends_InvalidAgg_Returns400()
    {
        var res = await _client.GetAsync("/api/trends?agg=week");
        Assert.Equal(HttpStatusCode.BadRequest, res.StatusCode);
    }

    [Fact]
    public async Task Trends_Unauthenticated_Returns401()
    {
        using var anon = _factory.CreateClient();
        var res = await anon.GetAsync("/api/trends");
        Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
    }

    [Fact]
    public async Task Trends_AllNodes_WhenNodeOmitted()
    {
        Seed();
        // 缺省 node → NodesWithSamples 全节点路径（文件库 owned=true 分支）
        var res = await _client.GetAsync($"/api/trends?keys=cpu&from={DayStart}&to={DayStart + 86400000}&agg=raw");
        Assert.Equal(HttpStatusCode.OK, res.StatusCode);
        var json = await res.Content.ReadFromJsonAsync<JsonElement>();
        Assert.True(json.GetProperty("nodes").GetProperty(NodeId).TryGetProperty("cpu", out _),
            await res.Content.ReadAsStringAsync());
    }

    [Fact]
    public async Task DailyReport_RealHttp()
    {
        Seed();
        var res = await _client.GetAsync("/api/trends/daily?date=2026-11-29");
        Assert.Equal(HttpStatusCode.OK, res.StatusCode);
        var json = await res.Content.ReadFromJsonAsync<JsonElement>();
        Assert.Equal("2026-11-29", json.GetProperty("date").GetString());
        var rows = json.GetProperty("rows");
        var target = rows.EnumerateArray()
            .FirstOrDefault(r => r.GetProperty("node_id").GetString() == NodeId);
        Assert.Equal(2, target.GetProperty("samples").GetInt64());
        Assert.Equal(27.5, target.GetProperty("cpu_avg").GetDouble());
        Assert.Equal(42.5, target.GetProperty("cpu_max").GetDouble());
        // 2 样本 < 80% → 断档标注
        Assert.Contains("gap", target.GetProperty("anomalies").EnumerateArray().Select(a => a.GetString()!));
    }

    [Fact]
    public async Task DailyReport_InvalidDate_Returns400()
    {
        var res = await _client.GetAsync("/api/trends/daily?date=bad");
        Assert.Equal(HttpStatusCode.BadRequest, res.StatusCode);
    }
}
