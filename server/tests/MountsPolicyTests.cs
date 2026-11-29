using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>对象存储挂载权限矩阵（FR-B2-4②）：list/status 只读放行；add/remove/mount/umount 限 Operator+；未知操作默认 Admin。</summary>
public class MountsPolicyTests
{
    [Theory]
    [InlineData("list", UserRole.ReadOnly, true)]
    [InlineData("status", UserRole.ReadOnly, true)]
    [InlineData("add", UserRole.ReadOnly, false)]
    [InlineData("add", UserRole.Operator, true)]
    [InlineData("remove", UserRole.Operator, true)]
    [InlineData("mount", UserRole.Operator, true)]
    [InlineData("umount", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Operator, false)]
    public void Allows_MapsOpsToRoles(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, MountsPolicy.Allows(op, role));
    }

    [Fact]
    public void Build_FlattensRequestFields()
    {
        var args = MountsOpArgs.Build(new MountsOpRequest("add", "media", "/mnt/media", "bkt", 3, "goofys", 0, 0));
        Assert.Equal(new[] { "op=add", "name=media", "mount_point=/mnt/media", "bucket=bkt", "target_ref_id=3", "tool=goofys" }, args);
    }

    [Fact]
    public void Build_OmitsEmptyFields()
    {
        var args = MountsOpArgs.Build(new MountsOpRequest("list", null, null, null, 0, null, 0, 0));
        Assert.Equal(new[] { "op=list" }, args);
    }
}
