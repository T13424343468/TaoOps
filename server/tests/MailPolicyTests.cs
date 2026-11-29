using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B11-1 MailPolicy 角色矩阵测试。</summary>
public class MailPolicyTests
{
    [Theory]
    [InlineData("status", UserRole.ReadOnly, true)]
    [InlineData("accounts_list", UserRole.ReadOnly, true)]
    [InlineData("accounts_list", UserRole.Operator, true)]
    [InlineData("setup", UserRole.ReadOnly, false)]
    [InlineData("setup", UserRole.Operator, false)]
    [InlineData("setup", UserRole.Admin, true)]
    [InlineData("account_add", UserRole.Admin, true)]
    [InlineData("account_add", UserRole.Operator, false)]
    [InlineData("account_remove", UserRole.Admin, true)]
    [InlineData("dkim_gen", UserRole.Admin, true)]
    [InlineData("relay_test", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.Admin, true)]
    [InlineData("unknown_op", UserRole.ReadOnly, false)]
    public void Allows_MatchesRoleMatrix(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, MailPolicy.Allows(op, role));
    }

    [Fact]
    public void Build_FlattensRequestFields()
    {
        var req = new MailOpRequest(Op: "account_add", Domain: "example.test", Hostname: null, User: "alice",
            Password: "pw123456", TimeoutMs: 60000);
        var args = MailOpArgs.Build(req);
        Assert.Contains("op=account_add", args);
        Assert.Contains("domain=example.test", args);
        Assert.Contains("user=alice", args);
        Assert.Contains("password=pw123456", args);
        Assert.DoesNotContain(args, a => a.StartsWith("from=", StringComparison.Ordinal));
    }

    [Fact]
    public void Build_OmitEmptyFields()
    {
        var args = MailOpArgs.Build(new MailOpRequest(Op: "status", Domain: null, Hostname: null, User: null,
            Password: null, Selector: null, From: null, To: null, Subject: null));
        Assert.Single(args);
        Assert.Equal("op=status", args[0]);
    }
}
