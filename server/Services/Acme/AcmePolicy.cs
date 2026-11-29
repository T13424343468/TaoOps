using TaoOps.Server.Auth;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// FR-B6-1/B6-2 ACME 证书操作权限策略：订单/凭据查询限 ReadOnly 及以上；
/// 订单创建/推进、DNS 凭据增删改、自动部署配置属变更动作限 Admin
/// （签发与部署涉及私钥生成与站点文件写入，默认拒绝口径同 MailPolicy）。
/// 单一正源，端点与矩阵测试共用。
/// </summary>
public static class AcmePolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "orders_list" or "orders_get" or "dns_list" => UserRole.ReadOnly,
        "order_create" or "order_poll" or "dns_add" or "dns_update" or "dns_remove"
            or "autodeploy_set" => UserRole.Admin,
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
