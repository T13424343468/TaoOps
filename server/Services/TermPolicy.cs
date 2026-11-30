using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-B7-1 终端录像审计权限策略：录像列表/回放/完整性校验均为只读操作
/// （回放只读口径），ReadOnly 及以上放行；未知操作默认 Admin（默认拒绝）。
/// 单一正源，端点与矩阵测试共用。
/// </summary>
public static class TermPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        // FR-B7-1：录像查看/回放/校验只读。
        "rec_list" or "rec_read" or "rec_verify" => UserRole.ReadOnly,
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

/// <summary>FR-B7-1 录像端点请求体（replay 分页参数；verify/list 仅用 id）。</summary>
public sealed record TermRecordingRequest(string? Id, int? Offset, int? Length, int TimeoutMs);
