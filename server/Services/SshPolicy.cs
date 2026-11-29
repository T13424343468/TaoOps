using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-B9-5 SSH 管理面操作权限策略：get_config/keys_list/logins/totp_status/
/// backups 为只读动作限 ReadOnly 及以上；set_port/keys_add/keys_remove/
/// totp_enable/totp_disable 为变更动作限 Admin（sshd 配置与 PAM 属高危变更，
/// 收紧到 Admin，默认拒绝口径同 SslPolicy）。单一正源，端点与矩阵测试共用。
/// </summary>
public static class SshPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "get_config" or "keys_list" or "logins" or "totp_status" or "backups" => UserRole.ReadOnly,
        "set_port" or "keys_add" or "keys_remove" or "totp_enable" or "totp_disable" or "rollback" => UserRole.Admin,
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

/// <summary>FR-B9-5 SSH 管理面端点请求体。</summary>
public sealed record SshOpRequest(string? Op, int? Port, string? Key, string? Fingerprint,
    int? Limit, int TimeoutMs);

/// <summary>把请求字段摊平成 key=value 参数（Agent 侧 parseKeyValues 约定）。</summary>
internal static class SshOpArgs
{
    public static IReadOnlyList<string> Build(SshOpRequest req)
    {
        var args = new List<string> { $"op={req.Op ?? ""}" };
        if (req.Port is int port) args.Add($"port={port}");
        if (!string.IsNullOrEmpty(req.Key)) args.Add($"key={req.Key}");
        if (!string.IsNullOrEmpty(req.Fingerprint)) args.Add($"fingerprint={req.Fingerprint}");
        if (req.Limit is int limit) args.Add($"limit={limit}");
        return args;
    }
}
