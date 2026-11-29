using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// 进程守护权限分级（FR-B1-7/B9-3）：查询只读，变更（set/delete/check）限操作员，
/// 未知操作默认 Admin（默认拒绝），未知角色拒绝。单一正源，端点与矩阵测试共用。
/// </summary>
public static class RuntimePolicy
{
    /// <summary>操作 → 最低角色。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "list" or "status" => UserRole.ReadOnly,
        "set" or "delete" or "check" => UserRole.Operator,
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

/// <summary>FR-B1-7/B9-3 进程守护请求：restart_cmd 为逗号分隔 argv（无 shell）。</summary>
public sealed record RuntimeOpRequest(string? Op, string? Id, string? Name, string? Match,
    string? MatchMode, string? RestartCmd, int? CooldownSec, bool? Enabled, int TimeoutMs = 30_000);

internal static class RuntimeOpArgs
{
    /// <summary>把请求字段摊平成 key=value 参数（Agent 侧 parseKeyValues 约定）。</summary>
    public static IReadOnlyList<string> Build(RuntimeOpRequest req)
    {
        var args = new List<string> { $"op={req.Op}" };
        if (!string.IsNullOrEmpty(req.Id)) args.Add($"id={req.Id}");
        if (!string.IsNullOrEmpty(req.Name)) args.Add($"name={req.Name}");
        if (!string.IsNullOrEmpty(req.Match)) args.Add($"match={req.Match}");
        if (!string.IsNullOrEmpty(req.MatchMode)) args.Add($"match_mode={req.MatchMode}");
        if (!string.IsNullOrEmpty(req.RestartCmd)) args.Add($"restart_cmd={req.RestartCmd}");
        if (req.CooldownSec is int c) args.Add($"cooldown_sec={c}");
        if (req.Enabled is bool e) args.Add($"enabled={(e ? "true" : "false")}");
        return args;
    }
}
