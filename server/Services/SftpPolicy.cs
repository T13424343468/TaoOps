using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// SFTP 连接与传输权限分级（FR-B7-2）：查询（list/queue）只读，变更与传输
/// （set/delete/test/enqueue/cancel/run）限操作员，未知操作默认 Admin（默认拒绝），
/// 未知角色拒绝。单一正源，端点与矩阵测试共用。
/// </summary>
public static class SftpPolicy
{
    /// <summary>操作 → 最低角色。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        "list" or "queue" => UserRole.ReadOnly,
        "set" or "delete" or "test" or "enqueue" or "cancel" or "run" => UserRole.Operator,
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

/// <summary>FR-B7-2 SFTP 操作请求：字段与被控端 sftp.manage 对齐。</summary>
public sealed record SftpOpRequest(string? Op, string? Id, string? Name, string? Host,
    int? Port, string? User, string? AuthMode, string? KeyPath, string? Secret,
    string? ConnId, string? Direction, string? Remote, string? Local, string? TaskId,
    int TimeoutMs = 60_000);

internal static class SftpOpArgs
{
    /// <summary>把请求字段摊平成 key=value 参数（Agent 侧 parseKeyValues 约定）。</summary>
    public static IReadOnlyList<string> Build(SftpOpRequest req)
    {
        var args = new List<string> { $"op={req.Op}" };
        if (!string.IsNullOrEmpty(req.Id)) args.Add($"id={req.Id}");
        if (!string.IsNullOrEmpty(req.Name)) args.Add($"name={req.Name}");
        if (!string.IsNullOrEmpty(req.Host)) args.Add($"host={req.Host}");
        if (req.Port is int p) args.Add($"port={p}");
        if (!string.IsNullOrEmpty(req.User)) args.Add($"user={req.User}");
        if (!string.IsNullOrEmpty(req.AuthMode)) args.Add($"auth_mode={req.AuthMode}");
        if (!string.IsNullOrEmpty(req.KeyPath)) args.Add($"key_path={req.KeyPath}");
        if (!string.IsNullOrEmpty(req.Secret)) args.Add($"secret_b64={Convert.ToBase64String(System.Text.Encoding.UTF8.GetBytes(req.Secret))}");
        if (!string.IsNullOrEmpty(req.ConnId)) args.Add($"conn_id={req.ConnId}");
        if (!string.IsNullOrEmpty(req.Direction)) args.Add($"direction={req.Direction}");
        if (!string.IsNullOrEmpty(req.Remote)) args.Add($"remote={req.Remote}");
        if (!string.IsNullOrEmpty(req.Local)) args.Add($"local={req.Local}");
        if (!string.IsNullOrEmpty(req.TaskId)) args.Add($"task_id={req.TaskId}");
        return args;
    }
}
