using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>统一软件管理权限矩阵（FR-B9-1）：list/versions 只读放行；service/uninstall/version_switch 限 Operator+；未知操作默认 Admin。</summary>
public class AppsPolicyTests
{
    [Theory]
    [InlineData("list", UserRole.ReadOnly, true)]
    [InlineData("versions", UserRole.ReadOnly, true)]
    [InlineData("service", UserRole.ReadOnly, false)]
    [InlineData("service", UserRole.Operator, true)]
    [InlineData("uninstall", UserRole.Operator, true)]
    [InlineData("version_switch", UserRole.Operator, true)]
    [InlineData("version_switch", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Operator, false)]
    public void Allows_MapsOpsToRoles(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, AppsPolicy.Allows(op, role));
    }

    [Fact]
    public void Build_FlattensRequestFields()
    {
        var args = AppsOpArgs.Build(new AppsOpRequest("version_switch", "myapp", null, null, "2.0", 0));
        Assert.Equal(new[] { "op=version_switch", "name=myapp", "version=2.0" }, args);
    }

    [Fact]
    public void Build_OmitsEmptyFields()
    {
        var args = AppsOpArgs.Build(new AppsOpRequest("list", null, null, null, null, 0));
        Assert.Equal(new[] { "op=list" }, args);
    }
}
