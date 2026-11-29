using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// 反向代理规则权限策略（FR-B1-5）：查看规则为只读；
/// 增/改/删属变更动作，限 Operator 及以上。单一正源，端点与矩阵测试共用。
/// 未知操作默认 Admin（默认拒绝）。
/// </summary>
public static class ProxyPolicy
{
    /// <summary>操作 → 最低角色。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "list" => UserRole.ReadOnly,
        "add" or "update" or "delete" => UserRole.Operator,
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
