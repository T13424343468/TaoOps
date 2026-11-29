using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B9-5 SSH 管理面权限矩阵：get_config/keys_list/logins/totp_status/
/// backups=ReadOnly+；set_port/keys_add/keys_remove/totp_enable/totp_disable/
/// rollback=Admin（sshd 配置与 PAM 高危变更收紧）；未知操作默认拒绝。
/// </summary>
public class SshPolicyTests
{
    [Theory]
    [InlineData("get_config", UserRole.ReadOnly, true)]
    [InlineData("keys_list", UserRole.ReadOnly, true)]
    [InlineData("logins", UserRole.ReadOnly, true)]
    [InlineData("totp_status", UserRole.ReadOnly, true)]
    [InlineData("backups", UserRole.ReadOnly, true)]
    [InlineData("set_port", UserRole.ReadOnly, false)]
    [InlineData("set_port", UserRole.Operator, false)]
    [InlineData("set_port", UserRole.Admin, true)]
    [InlineData("keys_add", UserRole.Admin, true)]
    [InlineData("keys_remove", UserRole.Admin, true)]
    [InlineData("totp_enable", UserRole.Admin, true)]
    [InlineData("totp_disable", UserRole.Admin, true)]
    [InlineData("rollback", UserRole.Admin, true)]
    [InlineData("rollback", UserRole.Operator, false)]
    public void Matrix_MatchesContract(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, SshPolicy.Allows(op, role));
    }

    [Fact]
    public void UnknownOp_DefaultsAdmin()
    {
        Assert.Equal(UserRole.Admin, SshPolicy.RequiredRole("reboot_node"));
        Assert.False(SshPolicy.Allows("reboot_node", UserRole.Operator));
    }

    [Fact]
    public void Args_FlattensRequestFields()
    {
        var req = new SshOpRequest("keys_add", null,
            "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIB== ops@laptop", null, null, 30_000);
        var args = SshOpArgs.Build(req);
        Assert.Contains("op=keys_add", args);
        // 公钥含空格：key=value 按首个 = 切分，值整体保留
        Assert.Contains(args, a => a.StartsWith("key=ssh-ed25519 "));
        Assert.Equal(2, args.Count);
    }

    [Fact]
    public void Args_PortLimitPassed()
    {
        var req = new SshOpRequest("set_port", 19330, null, null, null, 30_000);
        var args = SshOpArgs.Build(req);
        Assert.Contains("port=19330", args);
        var req2 = new SshOpRequest("logins", null, null, null, 25, 30_000);
        Assert.Contains("limit=25", SshOpArgs.Build(req2));
    }
}
