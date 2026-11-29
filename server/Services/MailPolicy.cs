using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-B11-1 自建邮局操作权限策略：status/accounts_list 为只读限 ReadOnly 及以上；
/// setup/account_add/account_remove/dkim_gen/relay_test 属变更动作限 Admin
/// （Postfix/Dovecot 配置与系统账号属高危变更，默认拒绝口径同 SshPolicy）。
/// 单一正源，端点与矩阵测试共用。
/// </summary>
public static class MailPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "status" or "accounts_list" => UserRole.ReadOnly,
        "setup" or "account_add" or "account_remove" or "dkim_gen" or "relay_test" => UserRole.Admin,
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

/// <summary>FR-B11-1 邮局端点请求体。</summary>
public sealed record MailOpRequest(string? Op = null, string? Domain = null, string? Hostname = null, string? User = null,
    string? Password = null, string? Selector = null, string? From = null, string? To = null, string? Subject = null,
    int TimeoutMs = 120000);

/// <summary>把请求字段摊平成 key=value 参数（Agent 侧 args 约定）。</summary>
internal static class MailOpArgs
{
    public static IReadOnlyList<string> Build(MailOpRequest req)
    {
        var args = new List<string> { $"op={req.Op ?? ""}" };
        if (!string.IsNullOrEmpty(req.Domain)) args.Add($"domain={req.Domain}");
        if (!string.IsNullOrEmpty(req.Hostname)) args.Add($"hostname={req.Hostname}");
        if (!string.IsNullOrEmpty(req.User)) args.Add($"user={req.User}");
        if (!string.IsNullOrEmpty(req.Password)) args.Add($"password={req.Password}");
        if (!string.IsNullOrEmpty(req.Selector)) args.Add($"selector={req.Selector}");
        if (!string.IsNullOrEmpty(req.From)) args.Add($"from={req.From}");
        if (!string.IsNullOrEmpty(req.To)) args.Add($"to={req.To}");
        if (!string.IsNullOrEmpty(req.Subject)) args.Add($"subject={req.Subject}");
        return args;
    }
}
