using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-B1-6 站点调优权限分级：查询只读，变更限操作员，未知操作默认拒绝。
/// </summary>
public static class SiteSettingsPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "settings_get" => UserRole.ReadOnly,
        "settings_set" => UserRole.Operator,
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

/// <summary>FR-B1-6 站点调优请求：settings 为九项调优的任意 JSON 对象（settings_set 必填）。</summary>
public sealed record SiteSettingsRequest(string? Op, string? Settings, int? TimeoutMs);
