using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>任务管理器权限矩阵（FR-B9-2）：snapshot 只读放行；kill 限 Operator+；未知操作默认 Admin。</summary>
public class TasksPolicyTests
{
    [Theory]
    [InlineData("snapshot", UserRole.ReadOnly, true)]
    [InlineData("snapshot", UserRole.Operator, true)]
    [InlineData("kill", UserRole.ReadOnly, false)]
    [InlineData("kill", UserRole.Operator, true)]
    [InlineData("kill", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Operator, false)]
    public void Allows_MapsOpsToRoles(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, TasksPolicy.Allows(op, role));
    }

    [Fact]
    public void Build_FlattensRequestFields()
    {
        var args = TasksOpArgs.Build(new TasksOpRequest("kill", 777, "KILL", 0));
        Assert.Equal(new[] { "op=kill", "pid=777", "signal=KILL" }, args);
    }

    [Fact]
    public void Build_OmitsEmptyFields()
    {
        var args = TasksOpArgs.Build(new TasksOpRequest("snapshot", 0, null, 0));
        Assert.Equal(new[] { "op=snapshot" }, args);
    }
}
