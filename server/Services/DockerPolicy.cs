using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-A11 Docker 操作权限策略（PRD：容器终端/删除镜像限 Admin；
/// 启停限 Operator 及以上；列表/日志类只读操作放行 ReadOnly）。
/// 单一正源，端点与矩阵测试共用。
/// </summary>
public static class DockerPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。
    /// FR-B3-1~4 扩展：网络/卷/编排/建站——列表与用量统计只读放行 ReadOnly；
    /// 网络与卷的写操作、Compose 文件与栈生命周期限 Operator+；
    /// 容器建站改动公网入口（写站点 conf）限 Admin。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "list" or "logs" or "image_list" or "mirror_list" or "registry_list"
            or "network_list" or "volume_list" or "volume_usage"
            or "compose_check" or "compose_list" or "compose_files" or "compose_ps" or "compose_logs"
            => UserRole.ReadOnly,
        "start" or "stop" or "restart" or "image_pull"
            or "network_create" or "network_remove" or "network_connect" or "network_disconnect"
            or "volume_create" or "volume_remove"
            or "compose_save" or "compose_delete" or "compose_up" or "compose_down"
            => UserRole.Operator,
        "terminal" or "image_remove"
            or "mirror_add" or "mirror_remove" or "daemon_restart"
            or "registry_login" or "registry_logout"
            or "site_map" or "site_unmap"
            => UserRole.Admin,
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
