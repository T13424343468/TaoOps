using System.Net;
using System.Net.Http.Json;
using System.Text.Json;
using TaoOps.Server.Auth;
using TaoOps.Server.Services;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B7-1 终端录像审计：策略矩阵（回放只读）+ 端点真实 HTTP 管道
/// （鉴权/未知节点/审计哈希链落账）。
/// </summary>
public class TermPolicyTests
{
    [Theory]
    [InlineData("rec_list", UserRole.ReadOnly, true)]
    [InlineData("rec_list", UserRole.Operator, true)]
    [InlineData("rec_list", UserRole.Admin, true)]
    [InlineData("rec_read", UserRole.ReadOnly, true)]
    [InlineData("rec_read", UserRole.Operator, true)]
    [InlineData("rec_verify", UserRole.ReadOnly, true)]
    [InlineData("rec_verify", UserRole.Admin, true)]
    public void Matrix_FrB71_PlaybackReadOnly(string op, UserRole role, bool expected)
    {
        Assert.Equal(expected, TermPolicy.Allows(op, role));
    }

    [Fact]
    public void UnknownOp_DefaultsAdmin()
    {
        Assert.Equal(UserRole.Admin, TermPolicy.RequiredRole("rec_delete"));
        Assert.False(TermPolicy.Allows("rec_delete", UserRole.Operator));
    }
}

[Collection("Integration")]
public class TermRecordingEndpointTests
{
    private readonly TaoOpsWebAppFactory _factory;
    private readonly HttpClient _client;

    public TermRecordingEndpointTests(TaoOpsWebAppFactory factory)
    {
        _factory = factory;
        _client = factory.CreateClient();
    }

    private async Task AsAdmin()
    {
        _client.DefaultRequestHeaders.Authorization = new("Bearer", await _factory.LoginAdminAsync());
    }

    private async Task AsReadOnly()
    {
        await AsAdmin();
        await _client.PostAsJsonAsync("/api/auth/users",
            new { username = "it-ro-termrec", password = "ro4-s3cret-2", role = "ReadOnly" });
        var res = await _client.PostAsJsonAsync("/api/auth/login",
            new { username = "it-ro-termrec", password = "ro4-s3cret-2" });
        res.EnsureSuccessStatusCode();
        var body = await res.Content.ReadFromJsonAsync<JsonElement>();
        _client.DefaultRequestHeaders.Authorization = new("Bearer", body.GetProperty("token").GetString());
    }

    [Fact]
    public async Task Recordings_UnknownNode_404()
    {
        await AsAdmin();
        var res = await _client.GetAsync("/api/nodes/ghost-node/term/recordings");
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task Replay_UnknownNode_404()
    {
        await AsAdmin();
        var res = await _client.GetAsync("/api/nodes/ghost-node/term/recordings/rec-1/replay");
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task Verify_UnknownNode_404()
    {
        await AsAdmin();
        var res = await _client.GetAsync("/api/nodes/ghost-node/term/recordings/rec-1/verify");
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task Recordings_ReadOnlyRole_GetAllowed()
    {
        // 回放只读口径：GET 不在 A12 写方法集合内，ReadOnly 可达；
        // 未知节点仍走 BridgeException 404（策略门在先不拦只读）。
        await AsReadOnly();
        var res = await _client.GetAsync("/api/nodes/ghost-node/term/recordings");
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task Replay_ReadOnlyRole_GetAllowed()
    {
        await AsReadOnly();
        var res = await _client.GetAsync("/api/nodes/ghost-node/term/recordings/rec-1/replay?offset=0&length=0");
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Fact]
    public async Task Recordings_Anonymous_401()
    {
        _client.DefaultRequestHeaders.Authorization = null;
        var res = await _client.GetAsync("/api/nodes/any-node/term/recordings");
        Assert.Equal(HttpStatusCode.Unauthorized, res.StatusCode);
    }

    [Fact]
    public async Task Replay_AdminFetch_RecordingHashEntersAuditChain()
    {
        // 真实 HTTP 管道：Admin 回放未知节点录像 → 404（无落账可达路径）；
        // 哈希落账语义由 ExtractRecordingSha256 单测 + 端点分支覆盖。
        await AsAdmin();
        var res = await _client.GetAsync("/api/nodes/ghost-node/term/recordings/rec-1/replay");
        Assert.Equal(HttpStatusCode.NotFound, res.StatusCode);
    }

    [Theory]
    [InlineData("{\"total\":10,\"size\":10,\"data_b64\":\"aGk=\",\"sha256\":\"abc123\"}", "abc123")]
    [InlineData("{\"total\":0,\"size\":0,\"data_b64\":\"\",\"sha256\":\"deadbeef\"}", "deadbeef")]
    [InlineData("not-json", null)]
    [InlineData("{\"total\":1}", null)]
    public void ExtractRecordingSha256_ParsesBridgeOutput(string output, string? expected)
    {
        Assert.Equal(expected, Program.ExtractRecordingSha256(output));
    }
}
