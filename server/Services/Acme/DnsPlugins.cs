using System.Net.Http.Headers;
using System.Net.Http.Json;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// DNS 插件接口（B6-1）：DNS-01 挑战需要向权威 DNS 写入/清除 TXT 记录。
/// 三家实现走各自开放 API（Cloudflare 官方 v4；阿里云 RPC 签名；腾讯云 DNSPod TC3 签名）；
/// 测试/实弹环境注入 <see cref="StubDnsPlugin"/>（内存 TXT 表，供桩 DNS 服务器应答 pebble 验证）。
/// </summary>
public interface IDnsPlugin
{
    /// <summary>写入 TXT 记录（同一记录名可多条值，追加语义）。</summary>
    Task SetTxtRecordAsync(string recordName, string value, CancellationToken ct = default);

    /// <summary>清除指定 TXT 记录值（仅删本订单写入的那条）。</summary>
    Task RemoveTxtRecordAsync(string recordName, string value, CancellationToken ct = default);
}

/// <summary>插件工厂：按凭据记录构造对应插件（签发链路注入点，测试可替换）。</summary>
public static class DnsPluginFactory
{
    public static IDnsPlugin Create(DnsProviderStore.DnsProvider provider,
        (string AccessKey, string SecretKey) creds, HttpClient? http = null) =>
        provider.ProviderType switch
        {
            "cloudflare" => new CloudflareDnsPlugin(http ?? new HttpClient(), creds.AccessKey),
            "aliyun" => new AliyunDnsPlugin(http ?? new HttpClient(), creds.AccessKey, creds.SecretKey),
            "tencent" => new TencentDnsPlugin(http ?? new HttpClient(), creds.AccessKey, creds.SecretKey),
            _ => throw new ArgumentException($"不支持的 DNS 提供商：{provider.ProviderType}"),
        };
}

/// <summary>内存桩插件（测试/实弹）：TXT 记录表线程安全，可被桩 DNS 服务器读取应答 pebble。</summary>
public sealed class StubDnsPlugin : IDnsPlugin
{
    private readonly object _lock = new();
    private readonly Dictionary<string, List<string>> _txt = new();

    /// <summary>记录名 → TXT 值列表快照（桩 DNS 服务器应答用）。</summary>
    public IReadOnlyDictionary<string, List<string>> Snapshot()
    {
        lock (_lock)
        {
            return _txt.ToDictionary(kv => kv.Key, kv => new List<string>(kv.Value));
        }
    }

    public Task SetTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        lock (_lock)
        {
            if (!_txt.TryGetValue(recordName, out var list)) _txt[recordName] = list = [];
            if (!list.Contains(value)) list.Add(value);
        }
        return Task.CompletedTask;
    }

    public Task RemoveTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        lock (_lock)
        {
            if (_txt.TryGetValue(recordName, out var list))
            {
                list.Remove(value);
                if (list.Count == 0) _txt.Remove(recordName);
            }
        }
        return Task.CompletedTask;
    }
}

/// <summary>Cloudflare DNS 插件（官方 v4 API）：按 zone 名定位 → 创建/删除 TXT 记录。</summary>
public sealed class CloudflareDnsPlugin : IDnsPlugin
{
    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
    };

    private readonly HttpClient _http;
    private readonly string _token;

    public CloudflareDnsPlugin(HttpClient http, string apiToken)
    {
        _http = http;
        _http.BaseAddress = new Uri("https://api.cloudflare.com/client/v4/");
        _token = apiToken;
    }

    private HttpRequestMessage Authed(HttpMethod method, string path) =>
        new(method, path) { Headers = { Authorization = new AuthenticationHeaderValue("Bearer", _token) } };

    private async Task<string> ResolveZoneIdAsync(string recordName, CancellationToken ct)
    {
        // 记录名 _acme-challenge.www.example.com → 逐级上溯找 zone（example.com）。
        var parts = recordName.Split('.');
        for (var i = 1; i < parts.Length - 1; i++)
        {
            var zoneName = string.Join('.', parts[i..]);
            using var req = Authed(HttpMethod.Get, $"zones?name={Uri.EscapeDataString(zoneName)}");
            using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
            if (!resp.IsSuccessStatusCode) continue;
            var bodyText = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
            var body = JsonSerializer.Deserialize<JsonElement>(bodyText, JsonOpts);
            if (body.TryGetProperty("result", out var arr) && arr.ValueKind == JsonValueKind.Array && arr.GetArrayLength() > 0)
                return arr[0].GetProperty("id").GetString()!;
        }
        throw new InvalidOperationException($"Cloudflare：未找到 {recordName} 对应的 zone。");
    }

    public async Task SetTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        var zoneId = await ResolveZoneIdAsync(recordName, ct).ConfigureAwait(false);
        var payload = new
        {
            type = "TXT",
            name = recordName,
            content = value,
            ttl = 60,
        };
        using var req = Authed(HttpMethod.Post, $"zones/{zoneId}/dns_records");
        req.Content = new StringContent(JsonSerializer.Serialize(payload, JsonOpts), Encoding.UTF8, "application/json");
        using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
        if (!resp.IsSuccessStatusCode)
            throw new InvalidOperationException($"Cloudflare 写 TXT 失败：{(int)resp.StatusCode} {await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false)}");
    }

    public async Task RemoveTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        var zoneId = await ResolveZoneIdAsync(recordName, ct).ConfigureAwait(false);
        using var listReq = Authed(HttpMethod.Get,
            $"zones/{zoneId}/dns_records?type=TXT&name={Uri.EscapeDataString(recordName)}");
        using var listResp = await _http.SendAsync(listReq, ct).ConfigureAwait(false);
        if (!listResp.IsSuccessStatusCode)
            throw new InvalidOperationException($"Cloudflare 查询 TXT 失败：{(int)listResp.StatusCode}");
        var listText = await listResp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
        var body = JsonSerializer.Deserialize<JsonElement>(listText, JsonOpts);
        if (!body.TryGetProperty("result", out var arr) || arr.ValueKind != JsonValueKind.Array) return;
        foreach (var rec in arr.EnumerateArray())
        {
            if (rec.TryGetProperty("content", out var c) && c.GetString() == value &&
                rec.TryGetProperty("id", out var id))
            {
                using var delReq = Authed(HttpMethod.Delete, $"zones/{zoneId}/dns_records/{id.GetString()}");
                using var delResp = await _http.SendAsync(delReq, ct).ConfigureAwait(false);
                if (!delResp.IsSuccessStatusCode)
                    throw new InvalidOperationException($"Cloudflare 删除 TXT 失败：{(int)delResp.StatusCode}");
            }
        }
    }
}

/// <summary>阿里云 DNS 插件（RPC 签名，HMAC-SHA1）：AddDomainRecord / DeleteDomainRecord。</summary>
public sealed class AliyunDnsPlugin : IDnsPlugin
{
    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
    };

    private readonly HttpClient _http;
    private readonly string _ak;
    private readonly string _sk;

    public AliyunDnsPlugin(HttpClient http, string accessKey, string secretKey)
    {
        _http = http;
        _http.BaseAddress = new Uri("https://alidns.aliyuncs.com/");
        _ak = accessKey;
        _sk = secretKey;
    }

    private string Sign(Dictionary<string, string> parameters)
    {
        var sorted = parameters.OrderBy(kv => kv.Key, StringComparer.Ordinal);
        var query = string.Join("&", sorted.Select(kv =>
            $"{Uri.EscapeDataString(kv.Key)}={Uri.EscapeDataString(kv.Value)}"));
        var stringToSign = "GET&%2F&" + Uri.EscapeDataString(query);
        using var hmac = new HMACSHA1(Encoding.UTF8.GetBytes(_sk + "&"));
        return Convert.ToBase64String(hmac.ComputeHash(Encoding.UTF8.GetBytes(stringToSign)));
    }

    private async Task<JsonElement> CallAsync(Dictionary<string, string> parameters, CancellationToken ct)
    {
        parameters["Format"] = "JSON";
        parameters["Version"] = "2015-01-09";
        parameters["AccessKeyId"] = _ak;
        parameters["SignatureMethod"] = "HMAC-SHA1";
        parameters["SignatureVersion"] = "1.0";
        parameters["SignatureNonce"] = Guid.NewGuid().ToString();
        parameters["Timestamp"] = DateTime.UtcNow.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'");
        parameters["Signature"] = Sign(parameters);
        var query = string.Join("&", parameters.Select(kv =>
            $"{Uri.EscapeDataString(kv.Key)}={Uri.EscapeDataString(kv.Value)}"));
        using var resp = await _http.GetAsync($"?{query}", ct).ConfigureAwait(false);
        var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
        if (!resp.IsSuccessStatusCode)
            throw new InvalidOperationException($"阿里云 DNS API 失败：{(int)resp.StatusCode} {body}");
        return JsonSerializer.Deserialize<JsonElement>(body, JsonOpts);
    }

    /// <summary>拆记录名为主域名与 RR：_acme-challenge.www.example.com → (example.com, _acme-challenge.www)。</summary>
    private static (string Domain, string Rr) SplitRecord(string recordName)
    {
        var parts = recordName.Split('.');
        if (parts.Length < 3) throw new ArgumentException($"记录名无法解析主域名：{recordName}");
        return (string.Join('.', parts[^2..]), string.Join('.', parts[..^2]));
    }

    public async Task SetTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        var (domain, rr) = SplitRecord(recordName);
        await CallAsync(new Dictionary<string, string>
        {
            ["Action"] = "AddDomainRecord",
            ["DomainName"] = domain,
            ["RR"] = rr,
            ["Type"] = "TXT",
            ["Value"] = value,
            ["TTL"] = "60",
        }, ct).ConfigureAwait(false);
    }

    public async Task RemoveTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        var (domain, rr) = SplitRecord(recordName);
        var describe = await CallAsync(new Dictionary<string, string>
        {
            ["Action"] = "DescribeDomainRecords",
            ["DomainName"] = domain,
            ["RRKeyWord"] = rr,
            ["TypeKeyWord"] = "TXT",
        }, ct).ConfigureAwait(false);
        if (!describe.TryGetProperty("DomainRecords", out var wrapper) ||
            !wrapper.TryGetProperty("Record", out var arr) || arr.ValueKind != JsonValueKind.Array) return;
        foreach (var rec in arr.EnumerateArray())
        {
            if (rec.TryGetProperty("Value", out var v) && v.GetString() == value &&
                rec.TryGetProperty("RecordId", out var id))
            {
                await CallAsync(new Dictionary<string, string>
                {
                    ["Action"] = "DeleteDomainRecord",
                    ["RecordId"] = id.GetString() ?? "",
                }, ct).ConfigureAwait(false);
            }
        }
    }
}

/// <summary>腾讯云 DNSPod 插件（TC3-HMAC-SHA256 签名）：CreateRecord / DeleteRecord。</summary>
public sealed class TencentDnsPlugin : IDnsPlugin
{
    private static readonly JsonSerializerOptions JsonOpts = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.CamelCase,
    };

    private readonly HttpClient _http;
    private readonly string _ak;
    private readonly string _sk;

    public TencentDnsPlugin(HttpClient http, string secretId, string secretKey)
    {
        _http = http;
        _http.BaseAddress = new Uri("https://dnspod.tencentcloudapi.com/");
        _ak = secretId;
        _sk = secretKey;
    }

    private async Task<JsonElement> CallAsync(string action, object payload, CancellationToken ct)
    {
        var host = "dnspod.tencentcloudapi.com";
        var service = "dnspod";
        var timestamp = DateTimeOffset.UtcNow.ToUnixTimeSeconds();
        var date = DateTimeOffset.FromUnixTimeSeconds(timestamp).UtcDateTime.ToString("yyyy-MM-dd");
        var payloadJson = JsonSerializer.Serialize(payload, payload.GetType(), JsonOpts);

        // TC3 签名（官方口径）：规范化请求 → 派生签名密钥 → HMAC-SHA256。
        var hashedPayload = Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(payloadJson))).ToLowerInvariant();
        var canonicalRequest = $"POST\n/\n\ncontent-type:application/json\nhost:{host}\n\ncontent-type;host\n{hashedPayload}";
        var credentialScope = $"{date}/{service}/tc3_request";
        var stringToSign = $"TC3-HMAC-SHA256\n{timestamp}\n{credentialScope}\n" +
            Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(canonicalRequest))).ToLowerInvariant();

        byte[] Hmac(byte[] key, byte[] data) => new HMACSHA256(key).ComputeHash(data);
        var kDate = Hmac(Encoding.UTF8.GetBytes($"TC3{_sk}"), Encoding.UTF8.GetBytes(date));
        var kService = Hmac(kDate, Encoding.UTF8.GetBytes(service));
        var kSigning = Hmac(kService, Encoding.UTF8.GetBytes("tc3_request"));
        var signature = Convert.ToHexString(Hmac(kSigning, Encoding.UTF8.GetBytes(stringToSign))).ToLowerInvariant();

        using var req = new HttpRequestMessage(HttpMethod.Post, "/")
        {
            Content = new StringContent(payloadJson, Encoding.UTF8, "application/json"),
        };
        // TC3 Authorization 含 "/"（credential scope），严格 auth-param 解析会拒，须免校验添加。
        req.Headers.TryAddWithoutValidation("Authorization",
            $"TC3-HMAC-SHA256 Credential={_ak}/{credentialScope}, SignedHeaders=content-type;host, Signature={signature}");
        req.Headers.Add("X-TC-Action", action);
        req.Headers.Add("X-TC-Version", "2021-03-23");
        req.Headers.Add("X-TC-Timestamp", timestamp.ToString());
        using var resp = await _http.SendAsync(req, ct).ConfigureAwait(false);
        var body = await resp.Content.ReadAsStringAsync(ct).ConfigureAwait(false);
        if (!resp.IsSuccessStatusCode)
            throw new InvalidOperationException($"腾讯云 DNS API 失败：{(int)resp.StatusCode} {body}");
        return JsonSerializer.Deserialize<JsonElement>(body, JsonOpts);
    }

    /// <summary>拆记录名为主域名与子记录：_acme-challenge.www.example.com → (example.com, _acme-challenge.www)。</summary>
    private static (string Domain, string SubDomain) SplitRecord(string recordName)
    {
        var parts = recordName.Split('.');
        if (parts.Length < 3) throw new ArgumentException($"记录名无法解析主域名：{recordName}");
        return (string.Join('.', parts[^2..]), string.Join('.', parts[..^2]));
    }

    public async Task SetTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        var (domain, subDomain) = SplitRecord(recordName);
        await CallAsync("CreateRecord", new
        {
            Domain = domain,
            SubDomain = subDomain,
            RecordType = "TXT",
            RecordLine = "默认",
            Value = value,
            TTL = 60,
        }, ct).ConfigureAwait(false);
    }

    public async Task RemoveTxtRecordAsync(string recordName, string value, CancellationToken ct = default)
    {
        var (domain, subDomain) = SplitRecord(recordName);
        var describe = await CallAsync("DescribeRecordList", new { Domain = domain, SubDomain = subDomain, RecordType = "TXT" }, ct)
            .ConfigureAwait(false);
        if (!describe.TryGetProperty("Response", out var respObj) ||
            !respObj.TryGetProperty("RecordList", out var arr) || arr.ValueKind != JsonValueKind.Array) return;
        foreach (var rec in arr.EnumerateArray())
        {
            if (rec.TryGetProperty("Value", out var v) && v.GetString() == value &&
                rec.TryGetProperty("RecordId", out var id))
            {
                await CallAsync("DeleteRecord", new { Domain = domain, RecordId = id.GetUInt64() }, ct)
                    .ConfigureAwait(false);
            }
        }
    }
}
