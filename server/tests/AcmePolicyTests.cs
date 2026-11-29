using TaoOps.Server.Auth;
using TaoOps.Server.Services.Acme;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B6-1/B6-2 AcmePolicy 分级鉴权矩阵：查询 ReadOnly、变更 Admin、未知操作默认拒绝。</summary>
public class AcmePolicyTests
{
    [Theory]
    [InlineData("orders_list", UserRole.ReadOnly, true)]
    [InlineData("orders_list", UserRole.Operator, true)]
    [InlineData("orders_list", UserRole.Admin, true)]
    [InlineData("orders_get", UserRole.ReadOnly, true)]
    [InlineData("dns_list", UserRole.ReadOnly, true)]
    [InlineData("order_create", UserRole.ReadOnly, false)]
    [InlineData("order_create", UserRole.Operator, false)]
    [InlineData("order_create", UserRole.Admin, true)]
    [InlineData("order_poll", UserRole.Admin, true)]
    [InlineData("order_poll", UserRole.ReadOnly, false)]
    [InlineData("dns_add", UserRole.Admin, true)]
    [InlineData("dns_add", UserRole.ReadOnly, false)]
    [InlineData("dns_update", UserRole.Admin, true)]
    [InlineData("dns_remove", UserRole.Operator, false)]
    [InlineData("autodeploy_set", UserRole.Admin, true)]
    [InlineData("autodeploy_set", UserRole.ReadOnly, false)]
    public void Allows_Matrix(string op, UserRole role, bool expected) =>
        Assert.Equal(expected, AcmePolicy.Allows(op, role));

    [Fact]
    public void UnknownOp_DefaultsToAdmin()
    {
        Assert.Equal(UserRole.Admin, AcmePolicy.RequiredRole("no_such_op"));
        Assert.False(AcmePolicy.Allows("no_such_op", UserRole.ReadOnly));
        Assert.False(AcmePolicy.Allows("no_such_op", UserRole.Operator));
        Assert.True(AcmePolicy.Allows("no_such_op", UserRole.Admin));
    }

    [Fact]
    public void UnknownRole_Rejected()
    {
        Assert.False(AcmePolicy.Allows("orders_list", (UserRole)999));
        Assert.False(AcmePolicy.Allows("order_create", (UserRole)999));
    }
}
