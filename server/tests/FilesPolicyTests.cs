using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-A25 在线文件编辑权限矩阵：file_read/file_write 均为变更动作限
/// Operator 及以上；未知操作默认拒绝（Admin 才放行）。
/// </summary>
public class FilesPolicyTests
{
    [Theory]
    [InlineData("file_read", UserRole.ReadOnly, false)]
    [InlineData("file_read", UserRole.Operator, true)]
    [InlineData("file_read", UserRole.Admin, true)]
    [InlineData("file_write", UserRole.ReadOnly, false)]
    [InlineData("file_write", UserRole.Operator, true)]
    [InlineData("file_write", UserRole.Admin, true)]
    public void Matrix_MatchesContract(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, FilesPolicy.Allows(op, role));
    }

    [Theory]
    [InlineData("download", UserRole.ReadOnly, true)]
    [InlineData("download", UserRole.Admin, true)]
    [InlineData("trash_list", UserRole.ReadOnly, true)]
    [InlineData("trash_delete", UserRole.ReadOnly, false)]
    [InlineData("trash_delete", UserRole.Operator, true)]
    [InlineData("trash_restore", UserRole.ReadOnly, false)]
    [InlineData("trash_restore", UserRole.Operator, true)]
    [InlineData("trash_purge", UserRole.Operator, true)]
    [InlineData("trash_purge", UserRole.Admin, true)]
    [InlineData("trash_clean", UserRole.ReadOnly, false)]
    [InlineData("trash_clean", UserRole.Operator, true)]
    public void Matrix_FrB41B42_Extensions(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, FilesPolicy.Allows(op, role));
    }

    [Theory]
    [InlineData("search", UserRole.ReadOnly, true)]
    [InlineData("search", UserRole.Operator, true)]
    [InlineData("search", UserRole.Admin, true)]
    public void Matrix_FrB43_Search(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, FilesPolicy.Allows(op, role));
    }

    [Theory]
    [InlineData("share_list", UserRole.ReadOnly, true)]
    [InlineData("share_list", UserRole.Operator, true)]
    [InlineData("share_create", UserRole.ReadOnly, false)]
    [InlineData("share_create", UserRole.Operator, true)]
    [InlineData("share_revoke", UserRole.ReadOnly, false)]
    [InlineData("share_revoke", UserRole.Operator, true)]
    [InlineData("batch_create", UserRole.ReadOnly, false)]
    [InlineData("batch_create", UserRole.Operator, true)]
    [InlineData("batch_start", UserRole.Operator, true)]
    [InlineData("batch_status", UserRole.ReadOnly, false)]
    public void Matrix_FrB44B45_Extensions(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, FilesPolicy.Allows(op, role));
    }

    [Fact]
    public void UnknownOp_DefaultsAdmin()
    {
        Assert.Equal(UserRole.Admin, FilesPolicy.RequiredRole("chmod"));
        Assert.False(FilesPolicy.Allows("chmod", UserRole.Operator));
    }

    [Fact]
    public void Args_FlattensRequestFields()
    {
        var req = new FileEditRequest("file_write", "/etc/app/nginx.conf", "k=v", 30_000);
        var args = FileEditArgs.Build(req);
        Assert.Contains("op=file_write", args);
        Assert.Contains("path=/etc/app/nginx.conf", args);
        Assert.Contains("content=k=v", args);
        Assert.Equal(3, args.Count);
    }

    [Fact]
    public void Args_ReadOmitsContent()
    {
        var req = new FileEditRequest("file_read", "/etc/hosts", null, 30_000);
        var args = FileEditArgs.Build(req);
        Assert.Equal(2, args.Count);
        Assert.DoesNotContain(args, a => a.StartsWith("content="));
    }

    [Fact]
    public void UnknownTrashOp_DefaultsAdmin()
    {
        Assert.Equal(UserRole.Admin, FilesPolicy.RequiredRole("trash_nope"));
        Assert.False(FilesPolicy.Allows("trash_nope", UserRole.Operator));
    }
}
