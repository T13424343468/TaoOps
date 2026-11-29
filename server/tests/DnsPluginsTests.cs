using System.Net;
using System.Text;
using TaoOps.Server.Services.Acme;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B6-1 DNS 插件单测：三家 API 请求构造与签名（桩 HttpMessageHandler），桩插件读写语义。</summary>
public class DnsPluginsTests
{
    private sealed class RecordingHandler : HttpMessageHandler
    {
        public List<(Uri Url, string? Auth, string Body, Dictionary<string, string> Headers)> Requests { get; } = [];
        public string ResponseBody { get; set; } = "{}";

        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken ct)
        {
            string? auth = request.Headers.Authorization?.ToString();
            if (auth is null && request.Headers.TryGetValues("Authorization", out var v))
                auth = string.Join(",", v);
            var headers = request.Headers.ToDictionary(h => h.Key, h => string.Join(",", h.Value),
                StringComparer.OrdinalIgnoreCase);
            var body = request.Content is null
                ? "" : request.Content.ReadAsStringAsync(ct).GetAwaiter().GetResult();
            Requests.Add((request.RequestUri!, auth, body, headers));
            return Task.FromResult(new HttpResponseMessage(HttpStatusCode.OK)
            {
                Content = new StringContent(ResponseBody, Encoding.UTF8, "application/json"),
            });
        }
    }

    [Fact]
    public async Task Cloudflare_SendsBearerTokenAndTxtPayload()
    {
        var handler = new RecordingHandler
        {
            ResponseBody = """{"result":[{"id":"zone-1"}],"success":true}""",
        };
        var plugin = new CloudflareDnsPlugin(new HttpClient(handler), "cf-token-xyz");
        await plugin.SetTxtRecordAsync("_acme-challenge.www.example.com", "txt-value");
        // 第一步：逐级上溯定位 zone，首个请求查 www.example.com（桩命中即返回 zone-1）。
        Assert.Contains("/zones?name=www.example.com", handler.Requests[0].Url.ToString());
        Assert.Equal("Bearer cf-token-xyz", handler.Requests[0].Auth);
        // 第二步：创建 TXT 记录。
        Assert.Contains("/zones/zone-1/dns_records", handler.Requests[1].Url.ToString());
        Assert.Contains("\"type\":\"TXT\"", handler.Requests[1].Body);
        Assert.Contains("_acme-challenge.www.example.com", handler.Requests[1].Body);
        Assert.Contains("txt-value", handler.Requests[1].Body);
    }

    [Fact]
    public async Task Cloudflare_ZoneNotFound_Throws()
    {
        var handler = new RecordingHandler { ResponseBody = """{"result":[]}""" };
        var plugin = new CloudflareDnsPlugin(new HttpClient(handler), "tok");
        await Assert.ThrowsAsync<InvalidOperationException>(
            () => plugin.SetTxtRecordAsync("_acme-challenge.nope.example.com", "v"));
    }

    [Fact]
    public async Task Aliyun_SignsRequestWithHmacSha1()
    {
        var handler = new RecordingHandler
        {
            ResponseBody = """{"DomainRecords":{"Record":[{"RecordId":"123","Value":"txt-value"}]}}""",
        };
        var plugin = new AliyunDnsPlugin(new HttpClient(handler), "my-ak", "my-sk");
        await plugin.SetTxtRecordAsync("_acme-challenge.example.com", "txt-value");
        var url = handler.Requests[0].Url.ToString();
        // RPC 签名参数在位。
        Assert.Contains("SignatureMethod=HMAC-SHA1", url);
        Assert.Contains("Action=AddDomainRecord", url);
        Assert.Contains("DomainName=example.com", url);
        Assert.Contains("RR=_acme-challenge", url);
        Assert.Contains("Value=txt-value", url);
        Assert.Contains("Signature=", url);
        Assert.DoesNotContain("my-sk", url); // 密钥不出现在 URL
        // 删除链路：Describe → Delete。
        await plugin.RemoveTxtRecordAsync("_acme-challenge.example.com", "txt-value");
        Assert.Contains("Action=DescribeDomainRecords", handler.Requests[1].Url.ToString());
        Assert.Contains("Action=DeleteDomainRecord", handler.Requests[2].Url.ToString());
        Assert.Contains("RecordId=123", handler.Requests[2].Url.ToString());
    }

    [Fact]
    public async Task Tencent_UsesTc3Signature()
    {
        var handler = new RecordingHandler
        {
            ResponseBody = """{"Response":{"RecordList":[{"RecordId":42,"Value":"txt-value"}]}}""",
        };
        var plugin = new TencentDnsPlugin(new HttpClient(handler), "AKID-example", "my-sk");
        await plugin.SetTxtRecordAsync("_acme-challenge.example.com", "txt-value");
        var (url, auth, body, headers) = handler.Requests[0];
        Assert.Equal("https://dnspod.tencentcloudapi.com/", url.ToString());
        Assert.StartsWith("TC3-HMAC-SHA256 Credential=AKID-example/", auth);
        Assert.Contains("SignedHeaders=content-type;host", auth);
        // 腾讯云 DNSPod 请求体为 camelCase；Action 走 X-TC-Action 头。
        Assert.Contains("\"domain\":\"example.com\"", body);
        Assert.Contains("\"subDomain\":\"_acme-challenge\"", body);
        Assert.Equal("CreateRecord", headers["X-TC-Action"]);
        Assert.DoesNotContain("my-sk", body); // 密钥不出现在请求体
        // 删除链路：先 DescribeRecordList 再 DeleteRecord。
        await plugin.RemoveTxtRecordAsync("_acme-challenge.example.com", "txt-value");
        Assert.Equal("DescribeRecordList", handler.Requests[1].Headers["X-TC-Action"]);
        Assert.Equal("DeleteRecord", handler.Requests[2].Headers["X-TC-Action"]);
    }

    [Fact]
    public async Task StubPlugin_SetRemoveRoundTrip()
    {
        var stub = new StubDnsPlugin();
        await stub.SetTxtRecordAsync("_acme-challenge.example.com", "v1");
        await stub.SetTxtRecordAsync("_acme-challenge.example.com", "v1"); // 幂等
        await stub.SetTxtRecordAsync("_acme-challenge.example.com", "v2");
        var snap = stub.Snapshot();
        Assert.Equal(["v1", "v2"], snap["_acme-challenge.example.com"]);
        await stub.RemoveTxtRecordAsync("_acme-challenge.example.com", "v1");
        Assert.Equal(["v2"], stub.Snapshot()["_acme-challenge.example.com"]);
        await stub.RemoveTxtRecordAsync("_acme-challenge.example.com", "v2");
        Assert.False(stub.Snapshot().ContainsKey("_acme-challenge.example.com"));
        // 删除不存在的记录不抛。
        await stub.RemoveTxtRecordAsync("_acme-challenge.other.com", "v9");
    }

    [Fact]
    public void Factory_UnknownProvider_Throws()
    {
        Assert.Throws<ArgumentException>(() => DnsPluginFactory.Create(
            new DnsProviderStore.DnsProvider { ProviderType = "nope" }, ("a", "b")));
    }
}
