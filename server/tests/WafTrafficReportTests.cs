using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using Microsoft.Extensions.DependencyInjection;
using TaoOps.Server;
using TaoOps.Server.Waf;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B5-4 流量限制与攻击报表测试。</summary>
[Collection("Integration")]
public class WafTrafficReportTests
{
    private readonly TaoOpsWebAppFactory _factory;

    public WafTrafficReportTests(TaoOpsWebAppFactory factory) => _factory = factory;

    private HttpClient AdminClient()
    {
        var client = _factory.CreateClient();
        client.DefaultRequestHeaders.Authorization = new("Bearer", _factory.LoginAdminAsync().GetAwaiter().GetResult());
        return client;
    }

    [Fact]
    public void Generator_Emits_Traffic_Limits_When_Configured()
    {
        var ruleSet = new WafRuleSet { Settings = new WafSettings { Enabled = true, MaxBodySizeKb = 1024, GlobalRatePerMinute = 300 } };
        var bundle = OpenRestyConfigGenerator.Generate(ruleSet);
        Assert.Contains("local MAX_BODY_KB = 1024", bundle.AccessLua);
        Assert.Contains("local GLOBAL_RATE = 300", bundle.AccessLua);
        Assert.Contains("traffic-body", bundle.AccessLua);
        Assert.Contains("traffic-rate", bundle.AccessLua);
    }

    [Fact]
    public void Generator_Omits_Traffic_Limits_When_Zero()
    {
        var ruleSet = new WafRuleSet { Settings = new WafSettings { Enabled = true } };
        var bundle = OpenRestyConfigGenerator.Generate(ruleSet);
        Assert.Contains("local MAX_BODY_KB = 0", bundle.AccessLua);
        Assert.Contains("local GLOBAL_RATE = 0", bundle.AccessLua);
    }

    [Fact]
    public async Task Report_Aggregates_By_Rule_Ip_Uri()
    {
        var client = AdminClient();
        var store = _factory.Services.GetRequiredService<WafEventStore>();
        var nodeId = "report-node-" + Guid.NewGuid().ToString("N")[..8];
        store.Append(new WafEvent { NodeId = nodeId, Event = "deny", RuleId = "r1", RuleName = "SQL注入", Ip = "1.2.3.4", Uri = "/a?x=1", NormUri = "/a", Ts = 1700000000000 });
        store.Append(new WafEvent { NodeId = nodeId, Event = "deny", RuleId = "r1", RuleName = "SQL注入", Ip = "1.2.3.4", Uri = "/b", NormUri = "/b", Ts = 1700000001000 });
        store.Append(new WafEvent { NodeId = nodeId, Event = "deny", RuleId = "r2", RuleName = "扫描器", Ip = "5.6.7.8", Uri = "/c", NormUri = "/c", Ts = 1700000002000 });

        var resp = await client.GetAsync($"/api/waf/report?nodeId={nodeId}");
        Assert.Equal(HttpStatusCode.OK, resp.StatusCode);
        using var doc = JsonDocument.Parse(await resp.Content.ReadAsStringAsync());
        var root = doc.RootElement;
        Assert.Equal(3, root.GetProperty("total").GetInt32());
        // r1 has 2 hits and must rank first in by_rule.
        Assert.Contains("r1", root.GetProperty("by_rule")[0].ToString());
        Assert.Contains("1.2.3.4", root.GetProperty("by_ip")[0].ToString());
        Assert.Contains("/a", root.GetProperty("by_uri")[0].ToString());
    }

    [Fact]
    public async Task Report_Empty_Window_Returns_Zero_Total()
    {
        var client = AdminClient();
        var resp = await client.GetAsync($"/api/waf/report?nodeId=absent-{Guid.NewGuid():N}");
        Assert.Equal(HttpStatusCode.OK, resp.StatusCode);
        using var doc = JsonDocument.Parse(await resp.Content.ReadAsStringAsync());
        Assert.Equal(0, doc.RootElement.GetProperty("total").GetInt32());
    }

    [Fact]
    public async Task Report_Requires_Auth()
    {
        var client = _factory.CreateClient();
        var resp = await client.GetAsync("/api/waf/report");
        Assert.Equal(HttpStatusCode.Unauthorized, resp.StatusCode);
    }
}
