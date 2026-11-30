using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B3-1~4 Docker 扩展操作权限矩阵（PRD：网络/卷/编排/建站——
/// 列表与用量只读放行 ReadOnly；网络卷写操作与 Compose 生命周期限 Operator+；
/// 容器建站改动公网入口限 Admin）。
/// </summary>
public class DockerPolicyExtensionTests
{
    [Theory]
    [InlineData("network_list")]
    [InlineData("volume_list")]
    [InlineData("volume_usage")]
    [InlineData("compose_check")]
    [InlineData("compose_list")]
    [InlineData("compose_files")]
    [InlineData("compose_ps")]
    [InlineData("compose_logs")]
    public void ExtensionReadOps_AllowReadOnly(string op)
    {
        Assert.True(DockerPolicy.Allows(op, UserRole.ReadOnly));
        Assert.True(DockerPolicy.Allows(op, UserRole.Operator));
        Assert.True(DockerPolicy.Allows(op, UserRole.Admin));
    }

    [Theory]
    [InlineData("network_create")]
    [InlineData("network_remove")]
    [InlineData("network_connect")]
    [InlineData("network_disconnect")]
    [InlineData("volume_create")]
    [InlineData("volume_remove")]
    [InlineData("compose_save")]
    [InlineData("compose_delete")]
    [InlineData("compose_up")]
    [InlineData("compose_down")]
    public void ExtensionWriteOps_RequireOperatorPlus(string op)
    {
        Assert.False(DockerPolicy.Allows(op, UserRole.ReadOnly));
        Assert.True(DockerPolicy.Allows(op, UserRole.Operator));
        Assert.True(DockerPolicy.Allows(op, UserRole.Admin));
    }

    [Theory]
    [InlineData("site_map")]
    [InlineData("site_unmap")]
    public void SiteMappingOps_RequireAdmin(string op)
    {
        Assert.False(DockerPolicy.Allows(op, UserRole.ReadOnly));
        Assert.False(DockerPolicy.Allows(op, UserRole.Operator));
        Assert.True(DockerPolicy.Allows(op, UserRole.Admin));
    }

    [Fact]
    public void ExtensionUnknownOp_StillDefaultsToAdmin()
    {
        Assert.Equal(UserRole.Admin, DockerPolicy.RequiredRole("network_nope"));
        Assert.False(DockerPolicy.Allows("network_nope", UserRole.Operator));
    }

    [Fact]
    public void Build_PassesExtensionFields()
    {
        var req = new DockerOpRequest("network_create", "app-net", null, null, null,
            null, null, null, null, 30000,
            Driver: "bridge", Subnet: "172.28.0.0/16");
        var args = DockerOpArgs.Build(req);
        Assert.Contains("op=network_create", args);
        Assert.Contains("name=app-net", args);
        Assert.Contains("driver=bridge", args);
        Assert.Contains("subnet=172.28.0.0/16", args);
    }

    [Fact]
    public void Build_PassesSiteMapFields()
    {
        var req = new DockerOpRequest("site_map", "blog", null, null, null,
            null, null, null, null, 30000,
            Container: "web", Port: 8080, Domains: "blog.example.com");
        var args = DockerOpArgs.Build(req);
        Assert.Contains("container=web", args);
        Assert.Contains("port=8080", args);
        Assert.Contains("domains=blog.example.com", args);
    }

    [Fact]
    public void Build_PassesComposeFields()
    {
        var req = new DockerOpRequest("compose_save", "app.yml", null, null, null,
            null, null, null, null, 30000,
            Project: "web", File: "app.yml", ContentB64: "c2VydmljZXM6IHt9");
        var args = DockerOpArgs.Build(req);
        Assert.Contains("project=web", args);
        Assert.Contains("file=app.yml", args);
        Assert.Contains("content_b64=c2VydmljZXM6IHt9", args);
    }

    [Fact]
    public void Build_OmitsEmptyExtensionFields()
    {
        var req = new DockerOpRequest("list", null, null, null, null, null, null, null, null, 30000);
        var args = DockerOpArgs.Build(req);
        Assert.DoesNotContain(args, a => a.StartsWith("driver="));
        Assert.DoesNotContain(args, a => a.StartsWith("subnet="));
        Assert.DoesNotContain(args, a => a.StartsWith("container="));
        Assert.DoesNotContain(args, a => a.StartsWith("port="));
        Assert.DoesNotContain(args, a => a.StartsWith("domains="));
        Assert.DoesNotContain(args, a => a.StartsWith("project="));
        Assert.DoesNotContain(args, a => a.StartsWith("file="));
        Assert.DoesNotContain(args, a => a.StartsWith("content_b64="));
    }
}
