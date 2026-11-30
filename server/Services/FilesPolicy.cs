using TaoOps.Server.Auth;

namespace TaoOps.Server.Services;

/// <summary>
/// FR-A25 在线文件编辑权限策略 + FR-B4-1/B4-2 文件扩展（下载/回收站）：
/// 查询类（file_read/download/trash_list）只读放行；变更类
/// （file_write/trash_delete/trash_restore/trash_purge/trash_clean）限
/// Operator 及以上；未知操作默认 Admin（默认拒绝）。单一正源，端点与
/// 矩阵测试共用。
/// </summary>
public static class FilesPolicy
{
    /// <summary>操作 → 最低角色。未知操作默认 Admin（默认拒绝）。</summary>
    public static UserRole RequiredRole(string op) => op switch
    {
        // FR-A25 既有口径：配置文件读写均属敏感操作，保持 Operator。
        "file_read" or "file_write" => UserRole.Operator,
        // FR-B4-1/B4-2 扩展：下载与回收站查看只读；回收站变更限操作员。
        "download" or "trash_list" => UserRole.ReadOnly,
        // FR-B4-3 扩展：搜索为只读操作。
        "search" => UserRole.ReadOnly,
        // FR-B4-4/5 扩展：分享列表与批量状态查看只读；创建/撤销/队列变更限操作员。
        "share_list" => UserRole.ReadOnly,
        "share_create" or "share_revoke" or "batch_create" or "batch_start" or
        "batch_progress" or "batch_complete" or "batch_fail" => UserRole.Operator,
        "trash_delete" or "trash_restore" or "trash_purge" or "trash_clean" => UserRole.Operator,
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

/// <summary>FR-A25 文件编辑端点请求体。</summary>
public sealed record FileEditRequest(string? Op, string? Path, string? Content, int TimeoutMs);

/// <summary>FR-B4-3 文件搜索端点请求体。</summary>
public sealed record FileSearchRequest(string? Root, string? Name, string? Content, string? Ext, int? LimitFiles, int TimeoutMs);

/// <summary>FR-B4-4/5 外链与批量端点请求体（op 必填，字段随 op 取用）。</summary>
public sealed record FileShareBatchRequest(string? Op, string? Path, string? Id, string? Token, string? Files, int TimeoutMs);

/// <summary>把请求字段摊平成 key=value 参数（Agent 侧 parseKeyValues 约定）。</summary>
internal static class FileEditArgs
{
    public static IReadOnlyList<string> Build(FileEditRequest req)
    {
        var args = new List<string> { $"op={req.Op}" };
        if (!string.IsNullOrEmpty(req.Path)) args.Add($"path={req.Path}");
        if (req.Content is not null) args.Add($"content={req.Content}");
        return args;
    }
}
