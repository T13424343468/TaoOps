using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// Web 服务器与 PHP 多版本操作权限策略（FR-B1-1/B1-2）：探测、版本与扩展查询、
/// 配置读取为只读；服务启停、PHP 切换、扩展安装、配置变更限 Operator 及以上。
/// 单一正源，端点与矩阵测试共用。未知操作默认 Admin（默认拒绝）。
/// </summary>
public static class WebServerPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "detect" or "php_versions" or "php_current" or "ext_list" or "config_get" => UserRole.ReadOnly,
        "service" or "php_switch" or "ext_install" or "config_set" => UserRole.Operator,
        _ => UserRole.Admin,
    };

    private static readonly Dictionary<UserRole, int> Rank = new()
    {
        [UserRole.ReadOnly] = 0,
        [UserRole.Operator] = 1,
        [UserRole.Admin] = 2,
    };

    /// <summary>角色是否满足操作的最低角色要求；未知角色拒绝。</summary>
    public static bool Allows(string op, UserRole role) =>
        Rank.TryGetValue(role, out var rank) && rank >= Rank[RequiredRole(op)];
}

/// <summary>FR-B1-1/B1-2 Web 服务器操作端点请求体。</summary>
public sealed record WebServerOpRequest(string? Op, string? Action, string? Unit, string? Version, string? Name, string? Content, int TimeoutMs);

/// <summary>把请求字段摊平成 key=value 参数（Agent 侧 parseKeyValues 约定）。</summary>
internal static class WebServerOpArgs
{
    public static IReadOnlyList<string> Build(WebServerOpRequest req)
    {
        var args = new List<string> { $"op={req.Op ?? ""}" };
        if (!string.IsNullOrEmpty(req.Action)) args.Add($"action={req.Action}");
        if (!string.IsNullOrEmpty(req.Unit)) args.Add($"unit={req.Unit}");
        if (!string.IsNullOrEmpty(req.Version)) args.Add($"version={req.Version}");
        if (!string.IsNullOrEmpty(req.Name)) args.Add($"name={req.Name}");
        if (!string.IsNullOrEmpty(req.Content)) args.Add($"content={req.Content}");
        return args;
    }
}
