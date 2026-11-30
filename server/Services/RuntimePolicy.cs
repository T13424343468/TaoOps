using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// 运行时权限分级（FR-B1-7/B9-3 守护 + FR-B1-4 项目）：查询只读，
/// 变更（set/delete/check/project_create/project_start/project_stop/project_enable/project_delete）限操作员，
/// 未知操作默认 Admin（默认拒绝），未知角色拒绝。单一正源，端点与矩阵测试共用。
/// </summary>
public static class RuntimePolicy
{
    /// <summary>操作 → 最低角色。project_* 走 runtime.projects 通道，同表分级。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "list" or "status" or "project_list" or "project_status" => UserRole.ReadOnly,
        "set" or "delete" or "check"
            or "project_create" or "project_start" or "project_stop"
            or "project_enable" or "project_delete" => UserRole.Operator,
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

/// <summary>FR-B1-7/B9-3 进程守护 + FR-B1-4 项目请求：restart_cmd 为逗号分隔 argv（无 shell）；
/// project_* 操作走 runtime.projects 通道（kind/start_cmd/work_dir/port/autostart/enable）。</summary>
public sealed record RuntimeOpRequest(string? Op, string? Id, string? Name, string? Match,
    string? MatchMode, string? RestartCmd, int? CooldownSec, bool? Enabled,
    string? Kind = null, string? StartCmd = null, string? WorkDir = null,
    int? Port = null, bool? Autostart = null, bool? Enable = null, int TimeoutMs = 30_000);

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
        // FR-B1-4 项目字段（仅 project_* 操作消费；守护通道忽略）
        if (!string.IsNullOrEmpty(req.Kind)) args.Add($"kind={req.Kind}");
        if (!string.IsNullOrEmpty(req.StartCmd)) args.Add($"start_cmd={req.StartCmd}");
        if (!string.IsNullOrEmpty(req.WorkDir)) args.Add($"work_dir={req.WorkDir}");
        if (req.Port is int p) args.Add($"port={p}");
        if (req.Autostart is bool a) args.Add($"autostart={(a ? "true" : "false")}");
        if (req.Enable is bool en) args.Add($"enable={(en ? "true" : "false")}");
        return args;
    }
}
