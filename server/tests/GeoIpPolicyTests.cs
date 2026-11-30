using TaoOps.Server.Auth;
using TaoOps.Server.Services;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B5-5 离线 IP 库权限策略矩阵：查询类只读、变更类操作员、未知默认拒绝。
/// </summary>
public class GeoIpPolicyTests
{
    [Theory]
    [InlineData("match_test", UserRole.ReadOnly, true)]
    [InlineData("match_test", UserRole.Operator, true)]
    [InlineData("match_test", UserRole.Admin, true)]
    [InlineData("rules", UserRole.ReadOnly, true)]
    [InlineData("rules", UserRole.Operator, true)]
    [InlineData("report", UserRole.ReadOnly, true)]
    [InlineData("report", UserRole.Admin, true)]
    [InlineData("reload", UserRole.ReadOnly, false)]
    [InlineData("reload", UserRole.Operator, true)]
    [InlineData("reload", UserRole.Admin, true)]
    [InlineData("set_rules", UserRole.ReadOnly, false)]
    [InlineData("set_rules", UserRole.Operator, true)]
    [InlineData("set_rules", UserRole.Admin, true)]
    public void Allows_MatchesRoleMatrix(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, GeoIpPolicy.Allows(op, role));
    }

    [Fact]
    public void UnknownOp_DefaultsToAdmin()
    {
        Assert.Equal(UserRole.Admin, GeoIpPolicy.RequiredRole("geo_delete"));
        Assert.False(GeoIpPolicy.Allows("geo_delete", UserRole.Operator));
    }
}
