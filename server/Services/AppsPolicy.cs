using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// 统一软件管理操作权限策略（FR-B9-1）：软件列表与版本查询为只读；
/// 服务启停、卸载、版本切换属变更动作，限 Operator 及以上。单一正源，端点与矩阵测试共用。
/// </summary>
public static class AppsPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "list" or "versions" => UserRole.ReadOnly,
        "service" or "uninstall" or "version_switch" => UserRole.Operator,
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

/// <summary>FR-B9-1 统一软件管理端点请求体。</summary>
public sealed record AppsOpRequest(string? Op, string? Name, string? Action, string? Unit, string? Version, int TimeoutMs);

/// <summary>把请求字段摊平成 key=value 参数（Agent 侧 parseKeyValues 约定）。</summary>
internal static class AppsOpArgs
{
    public static IReadOnlyList<string> Build(AppsOpRequest req)
    {
        var args = new List<string> { $"op={req.Op ?? ""}" };
        if (!string.IsNullOrEmpty(req.Name)) args.Add($"name={req.Name}");
        if (!string.IsNullOrEmpty(req.Action)) args.Add($"action={req.Action}");
        if (!string.IsNullOrEmpty(req.Unit)) args.Add($"unit={req.Unit}");
        if (!string.IsNullOrEmpty(req.Version)) args.Add($"version={req.Version}");
        return args;
    }
}

/// <summary>
/// 任务管理器操作权限策略（FR-B9-2）：四区快照为只读；进程终止属变更动作，
/// 限 Operator 及以上。未知操作默认 Admin（默认拒绝）。
/// </summary>
public static class TasksPolicy
{
    public static UserRole RequiredRole(string op) => op switch
    {
        "snapshot" => UserRole.ReadOnly,
        "kill" => UserRole.Operator,
        _ => UserRole.Admin,
    };

    private static readonly Dictionary<UserRole, int> Rank = new()
    {
        [UserRole.ReadOnly] = 0,
        [UserRole.Operator] = 1,
        [UserRole.Admin] = 2,
    };

    public static bool Allows(string op, UserRole role) =>
        Rank.TryGetValue(role, out var rank) && rank >= Rank[RequiredRole(op)];
}

/// <summary>FR-B9-2 任务管理器端点请求体。</summary>
public sealed record TasksOpRequest(string? Op, int Pid, string? Signal, int TimeoutMs);

/// <summary>把任务管理器请求摊平成 key=value 参数。</summary>
internal static class TasksOpArgs
{
    public static IReadOnlyList<string> Build(TasksOpRequest req)
    {
        var args = new List<string> { $"op={req.Op ?? ""}" };
        if (req.Pid != 0) args.Add($"pid={req.Pid}");
        if (!string.IsNullOrEmpty(req.Signal)) args.Add($"signal={req.Signal}");
        return args;
    }
}

/// <summary>
/// 对象存储挂载操作权限策略（FR-B2-4②）：配置查询与状态为只读；挂载/卸载/增删属
/// 变更动作，限 Operator 及以上。未知操作默认 Admin（默认拒绝）。
/// </summary>
public static class MountsPolicy
{
    public static UserRole RequiredRole(string op) => op switch
    {
        "list" or "status" => UserRole.ReadOnly,
        "add" or "remove" or "mount" or "umount" => UserRole.Operator,
        _ => UserRole.Admin,
    };

    private static readonly Dictionary<UserRole, int> Rank = new()
    {
        [UserRole.ReadOnly] = 0,
        [UserRole.Operator] = 1,
        [UserRole.Admin] = 2,
    };

    public static bool Allows(string op, UserRole role) =>
        Rank.TryGetValue(role, out var rank) && rank >= Rank[RequiredRole(op)];
}

/// <summary>FR-B2-4② 对象存储挂载端点请求体。</summary>
public sealed record MountsOpRequest(string? Op, string? Name, string? MountPoint, string? Bucket, int TargetRefId, string? Tool, int Id, int TimeoutMs);

/// <summary>把挂载请求摊平成 key=value 参数。</summary>
internal static class MountsOpArgs
{
    public static IReadOnlyList<string> Build(MountsOpRequest req)
    {
        var args = new List<string> { $"op={req.Op ?? ""}" };
        if (!string.IsNullOrEmpty(req.Name)) args.Add($"name={req.Name}");
        if (!string.IsNullOrEmpty(req.MountPoint)) args.Add($"mount_point={req.MountPoint}");
        if (!string.IsNullOrEmpty(req.Bucket)) args.Add($"bucket={req.Bucket}");
        if (req.TargetRefId != 0) args.Add($"target_ref_id={req.TargetRefId}");
        if (!string.IsNullOrEmpty(req.Tool)) args.Add($"tool={req.Tool}");
        if (req.Id != 0) args.Add($"id={req.Id}");
        return args;
    }
}

/// <summary>
/// Linux 工具箱操作权限策略（FR-B9-4）：Swap 状态、DNS/时区/IP 查询为只读；
/// Swap 开关、DNS 改写、时区设置属变更动作，限 Operator 及以上。未知操作默认 Admin（默认拒绝）。
/// </summary>
public static class ToolboxPolicy
{
    public static UserRole RequiredRole(string op) => op switch
    {
        "swap_status" or "dns_get" or "tz_get" or "tz_list" or "ip_list" => UserRole.ReadOnly,
        "swap_toggle" or "dns_set" or "tz_set" => UserRole.Operator,
        _ => UserRole.Admin,
    };

    private static readonly Dictionary<UserRole, int> Rank = new()
    {
        [UserRole.ReadOnly] = 0,
        [UserRole.Operator] = 1,
        [UserRole.Admin] = 2,
    };

    public static bool Allows(string op, UserRole role) =>
        Rank.TryGetValue(role, out var rank) && rank >= Rank[RequiredRole(op)];
}

/// <summary>FR-B9-4 工具箱端点请求体。</summary>
public sealed record ToolboxOpRequest(string? Op, bool On, string? Device, string? Zone, string[]? Servers, int TimeoutMs);

/// <summary>把工具箱请求摊平成 key=value 参数。</summary>
internal static class ToolboxOpArgs
{
    public static IReadOnlyList<string> Build(ToolboxOpRequest req)
    {
        var args = new List<string> { $"op={req.Op ?? ""}" };
        if (req.On) args.Add("on=true");
        if (!string.IsNullOrEmpty(req.Device)) args.Add($"device={req.Device}");
        if (!string.IsNullOrEmpty(req.Zone)) args.Add($"zone={req.Zone}");
        if (req.Servers is { Length: > 0 }) args.Add($"servers={string.Join(",", req.Servers)}");
        return args;
    }
}
