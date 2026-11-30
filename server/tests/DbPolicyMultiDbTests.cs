using Xunit;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B2-1/2/3 多数据库扩展：DbPolicy 新操作分级矩阵。
/// 查询类（sqlite_check/binlog_status/quota_check）只读；
/// binlog_backup 限 Operator；binlog_restore/quota_set 限 Admin。
/// </summary>
public class DbPolicyMultiDbTests
{
    [Theory]
    [InlineData("sqlite_check", UserRole.ReadOnly, true)]
    [InlineData("binlog_status", UserRole.ReadOnly, true)]
    [InlineData("quota_check", UserRole.ReadOnly, true)]
    [InlineData("binlog_backup", UserRole.ReadOnly, false)]
    [InlineData("binlog_backup", UserRole.Operator, true)]
    [InlineData("binlog_restore", UserRole.Operator, false)]
    [InlineData("binlog_restore", UserRole.Admin, true)]
    [InlineData("quota_set", UserRole.Operator, false)]
    [InlineData("quota_set", UserRole.Admin, true)]
    public void Allows_MultiDbOps_RoleMatrix(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, DbPolicy.Allows(op, role));
    }

    [Fact]
    public void DbOpArgs_Build_ExtendedFields_Flatten()
    {
        var req = new DbOpRequest("binlog_restore", null, null, null, 0,
            Files: "mysql-bin.000001,mysql-bin.000002", StopDatetime: "2030-01-01 00:00:00");
        var args = DbOpArgs.Build(req);
        Assert.Contains("files=mysql-bin.000001,mysql-bin.000002", args);
        Assert.Contains("stop_datetime=2030-01-01 00:00:00", args);
    }

    [Fact]
    public void DbOpArgs_Build_QuotaFields_Flatten()
    {
        var req = new DbOpRequest("quota_set", null, null, null, 0,
            Limits: "shop:1073741824", Action: "notify");
        var args = DbOpArgs.Build(req);
        Assert.Contains("limits=shop:1073741824", args);
        Assert.Contains("action=notify", args);
    }
}
