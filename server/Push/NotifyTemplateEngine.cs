using System.Text.Encodings.Web;
using System.Text.Json;

namespace TaoOps.Server.Push;

/// <summary>
/// 通知模板引擎（FR-B10-1）：模板变量渲染 + 多渠道分发载荷组装。
/// 已知变量 {{title}}/{{level}}/{{source}}/{{node}}/{{detail}}/{{time}}；
/// 变量值缺失安全降级为空串，未知占位符原样保留，畸形括号不抛异常。
/// 不做渠道 SDK（微信/钉钉等统一走 webhook HTTP，契约 §NotifyTemplateEngine）。
/// </summary>
public static class NotifyTemplateEngine
{
    /// <summary>模板引擎支持的变量集合（单一正源，渲染与测试共用）。</summary>
    public static readonly IReadOnlyList<string> KnownVars =
        ["title", "level", "source", "node", "detail", "time"];

    /// <summary>把告警摊平成模板变量字典；time 为 UTC ISO 8601。</summary>
    public static Dictionary<string, string> VarsFrom(string title, string level, string source,
        string node, string detail, long tsMs) => new()
    {
        ["title"] = title ?? "",
        ["level"] = level ?? "",
        ["source"] = source ?? "",
        ["node"] = node ?? "",
        ["detail"] = detail ?? "",
        ["time"] = DateTimeOffset.FromUnixTimeMilliseconds(tsMs).UtcDateTime.ToString("yyyy-MM-ddTHH:mm:ssZ"),
    };

    /// <summary>渲染模板：已知变量替换（缺失→空串），未知占位符原样保留，null 模板返回空串。</summary>
    public static string Render(string? template, IReadOnlyDictionary<string, string> vars)
    {
        if (string.IsNullOrEmpty(template)) return "";
        var result = template;
        foreach (var key in KnownVars)
        {
            result = result.Replace("{{" + key + "}}", vars.TryGetValue(key, out var value) ? value ?? "" : "");
        }
        return result;
    }

    /// <summary>组装渠道载荷：有模板则渲染后包 JSON，否则用默认钉钉兼容文本载荷。</summary>
    public static string BuildPayload(PushChannel channel, IReadOnlyDictionary<string, string> vars)
    {
        string content;
        if (!string.IsNullOrEmpty(channel.Template))
        {
            content = Render(channel.Template, vars);
        }
        else
        {
            vars.TryGetValue("title", out var title);
            vars.TryGetValue("level", out var level);
            vars.TryGetValue("source", out var source);
            vars.TryGetValue("node", out var node);
            vars.TryGetValue("detail", out var detail);
            content = string.IsNullOrWhiteSpace(title)
                ? $"[{level}] {source}/{node}: {detail}"
                : $"{title} [{level}] {node}: {detail}";
        }
        return PayloadJson(new
        {
            msgtype = "text",
            text = new { content },
            title = vars.TryGetValue("title", out var t) ? t : "",
            source = vars.TryGetValue("source", out var s) ? s : "",
            level = vars.TryGetValue("level", out var lv) ? lv : "",
            node_id = vars.TryGetValue("node", out var n) ? n : "",
            detail = vars.TryGetValue("detail", out var d) ? d : "",
            time = vars.TryGetValue("time", out var tm) ? tm : "",
        });
    }

    /// <summary>载荷序列化：UTF-8 原样输出（不转 \uXXXX），webhook 端可读且仍为合法 JSON。</summary>
    private static string PayloadJson(object payload) =>
        JsonSerializer.Serialize(payload, new JsonSerializerOptions
        {
            Encoder = JavaScriptEncoder.UnsafeRelaxedJsonEscaping,
        });
}
