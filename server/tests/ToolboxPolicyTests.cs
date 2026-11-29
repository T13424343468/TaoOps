using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>Linux 工具箱权限矩阵（FR-B9-4）：查询只读放行；swap_toggle/dns_set/tz_set 限 Operator+；未知操作默认 Admin（默认拒绝）。</summary>
public class ToolboxPolicyTests
{
    [Theory]
    [InlineData("swap_status", UserRole.ReadOnly, true)]
    [InlineData("dns_get", UserRole.ReadOnly, true)]
    [InlineData("tz_get", UserRole.ReadOnly, true)]
    [InlineData("tz_list", UserRole.ReadOnly, true)]
    [InlineData("ip_list", UserRole.ReadOnly, true)]
    [InlineData("swap_toggle", UserRole.ReadOnly, false)]
    [InlineData("swap_toggle", UserRole.Operator, true)]
    [InlineData("dns_set", UserRole.ReadOnly, false)]
    [InlineData("dns_set", UserRole.Operator, true)]
    [InlineData("tz_set", UserRole.ReadOnly, false)]
    [InlineData("tz_set", UserRole.Operator, true)]
    [InlineData("unknown_op", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Operator, false)]
    public void Allows_MapsOpsToRoles(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, ToolboxPolicy.Allows(op, role));
    }

    [Fact]
    public void Build_FlattensRequestFields()
    {
        var args = ToolboxOpArgs.Build(new ToolboxOpRequest("dns_set", false, null, null, new[] { "1.0.0.1", "8.8.4.4" }, 0));
        Assert.Equal(new[] { "op=dns_set", "servers=1.0.0.1,8.8.4.4" }, args);
    }

    [Fact]
    public void Build_OmitsEmptyFields()
    {
        var args = ToolboxOpArgs.Build(new ToolboxOpRequest("tz_get", false, null, null, null, 0));
        Assert.Equal(new[] { "op=tz_get" }, args);
    }

    [Fact]
    public void Build_CarriesToggleAndZone()
    {
        var args = ToolboxOpArgs.Build(new ToolboxOpRequest("swap_toggle", true, "/dev/sdb", "Asia/Shanghai", null, 0));
        Assert.Equal(new[] { "op=swap_toggle", "on=true", "device=/dev/sdb", "zone=Asia/Shanghai" }, args);
    }
}
