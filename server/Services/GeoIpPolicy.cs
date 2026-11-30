using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-B5-5 离线 IP 库权限策略：匹配测试/规则查看/报表聚合只读
/// （ReadOnly 及以上放行）；规则热重载与规则保存为变更操作
/// （Operator 及以上）；未知操作默认 Admin（默认拒绝）。
/// 单一正源，端点与矩阵测试共用。
/// </summary>
public static class GeoIpPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        // FR-B5-5：查询类只读。
        "match_test" or "rules" or "report" => UserRole.ReadOnly,
        // 变更类：热重载与规则保存。
        "reload" or "set_rules" => UserRole.Operator,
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

/// <summary>FR-B5-5 GEO 操作请求体（op + 逗号分隔 IP 列表 + 规则 JSON）。</summary>
public sealed record GeoIpRequest(string Op, string? Ips, string? Rules);
