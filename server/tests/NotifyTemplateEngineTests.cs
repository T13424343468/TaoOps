using TaoOps.Server.Alerts;
using TaoOps.Server.Push;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>通知模板引擎矩阵（FR-B10-1）：已知变量替换、缺失安全降级、未知占位符保留、畸形括号不抛异常。</summary>
public class NotifyTemplateEngineTests
{
    private static Dictionary<string, string> Vars() => NotifyTemplateEngine.VarsFrom(
        "标题", "critical", "disk", "n1", "disk 95%", 1700000000000);

    [Fact]
    public void Render_ReplacesKnownVars()
    {
        var rendered = NotifyTemplateEngine.Render("{{title}} [{{level}}] {{node}}: {{detail}}", Vars());
        Assert.Equal("标题 [critical] n1: disk 95%", rendered);
    }

    [Fact]
    public void Render_MissingValue_DegradesToEmpty()
    {
        var vars = new Dictionary<string, string> { ["title"] = "" };
        var rendered = NotifyTemplateEngine.Render("A{{title}}B{{level}}", vars);
        Assert.Equal("AB", rendered);
    }

    [Fact]
    public void Render_UnknownPlaceholder_KeptAsIs()
    {
        var rendered = NotifyTemplateEngine.Render("{{title}} {{unknown}}", Vars());
        Assert.Equal("标题 {{unknown}}", rendered);
    }

    [Fact]
    public void Render_MalformedBraces_DoesNotThrow()
    {
        // 未闭合占位符不替换、不抛异常，原样保留。
        var rendered = NotifyTemplateEngine.Render("{title} {{title", Vars());
        Assert.Equal("{title} {{title", rendered);
    }

    [Fact]
    public void Render_NullOrEmptyTemplate_ReturnsEmpty()
    {
        Assert.Equal("", NotifyTemplateEngine.Render(null, Vars()));
        Assert.Equal("", NotifyTemplateEngine.Render("", Vars()));
    }

    [Fact]
    public void VarsFrom_TimeIsUtcIso8601()
    {
        var vars = NotifyTemplateEngine.VarsFrom("t", "critical", "s", "n", "d", 1700000000000);
        Assert.Equal("2023-11-14T22:13:20Z", vars["time"]);
    }

    [Fact]
    public void BuildPayload_WithTemplate_WrapsRenderedText()
    {
        var channel = new PushChannel { Name = "c", Template = "{{title}}|{{node}}" };
        var payload = NotifyTemplateEngine.BuildPayload(channel, Vars());
        Assert.Contains("标题|n1", payload);
        Assert.Contains("\"msgtype\":\"text\"", payload);
    }

    [Fact]
    public void BuildPayload_WithoutTemplate_UsesDefaultFormat()
    {
        var channel = new PushChannel { Name = "c" };
        var payload = NotifyTemplateEngine.BuildPayload(channel, Vars());
        Assert.Contains("标题 [critical] n1: disk 95%", payload);
        Assert.Contains("\"node_id\":\"n1\"", payload);
    }
}

/// <summary>渠道类型分发（B10-1）：log 渠道零成本兜底只落日志不外发；webhook 渠道照旧外发。</summary>
public class PushChannelTypeTests : IDisposable
{
    private readonly string _dataDir = Path.Combine(Path.GetTempPath(), $"taoops-push10-{Guid.NewGuid():N}");

    public void Dispose()
    {
        if (Directory.Exists(_dataDir)) Directory.Delete(_dataDir, recursive: true);
    }

    private static Alert Alert() => new()
    {
        Id = "a1", Source = "disk", Level = "critical", NodeId = "n1",
        Detail = "disk 95%", Ts = 1700000000000,
    };

    [Fact]
    public async Task LogChannel_DoesNotSendHttp_AppendsLog()
    {
        var channels = new PushChannelStore(_dataDir);
        var whitelist = new SsrfWhitelistStore(_dataDir);
        var log = new PushLogStore(_dataDir);
        var httpCalls = 0;
        var dispatcher = new PushDispatcher(channels, whitelist, log,
            clientFactory: () => new HttpClient(new StubHandler(_ =>
            {
                httpCalls++;
                return new HttpResponseMessage(System.Net.HttpStatusCode.OK);
            })));
        channels.Upsert(new PushChannel { Name = "local", Type = "log" });

        var results = await dispatcher.SendAsync(Alert());

        Assert.Equal(0, httpCalls);
        var result = Assert.Single(results);
        Assert.True(result.Ok);
        Assert.Equal(1, result.Attempts);
        var entry = Assert.Single(log.Query());
        Assert.Equal("(log)", entry.Url);
        Assert.True(entry.Ok);
    }

    [Fact]
    public async Task WebhookChannel_WithTemplate_SendsRenderedPayload()
    {
        var channels = new PushChannelStore(_dataDir);
        var whitelist = new SsrfWhitelistStore(_dataDir);
        var log = new PushLogStore(_dataDir);
        string? body = null;
        var dispatcher = new PushDispatcher(channels, whitelist, log,
            clientFactory: () => new HttpClient(new StubHandler(req =>
            {
                body = req.Content!.ReadAsStringAsync().GetAwaiter().GetResult();
                return new HttpResponseMessage(System.Net.HttpStatusCode.OK);
            })));
        channels.Upsert(new PushChannel { Name = "hook", Url = "http://hook.example/x", Template = "{{title}} @ {{node}}" });

        var results = await dispatcher.SendAsync(Alert());

        Assert.True(Assert.Single(results).Ok);
        Assert.Contains("TaoOps critical @ n1", body);
    }

    [Fact]
    public async Task UnknownType_TreatedAsWebhook()
    {
        var channels = new PushChannelStore(_dataDir);
        var whitelist = new SsrfWhitelistStore(_dataDir);
        var log = new PushLogStore(_dataDir);
        var httpCalls = 0;
        var dispatcher = new PushDispatcher(channels, whitelist, log,
            clientFactory: () => new HttpClient(new StubHandler(_ =>
            {
                httpCalls++;
                return new HttpResponseMessage(System.Net.HttpStatusCode.OK);
            })));
        channels.Upsert(new PushChannel { Name = "c", Url = "http://hook.example/x", Type = "weird" });

        await dispatcher.SendAsync(Alert());

        Assert.Equal(1, httpCalls);
    }

    private sealed class StubHandler(Func<HttpRequestMessage, HttpResponseMessage> responder) : HttpMessageHandler
    {
        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken cancellationToken)
            => Task.FromResult(responder(request));
    }
}
