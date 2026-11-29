using TaoOps.Server.Services.Acme;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B6-1 AcmeOrderStore 状态机与落盘测试。</summary>
public class AcmeOrderStoreTests : IDisposable
{
    private readonly string _dir = Path.Combine(Path.GetTempPath(), "taoops-acme-store-" + Guid.NewGuid().ToString("N"));
    private readonly AcmeOrderStore _store;

    public AcmeOrderStoreTests()
    {
        Directory.CreateDirectory(_dir);
        _store = new AcmeOrderStore(_dir);
    }

    public void Dispose()
    {
        Directory.Delete(_dir, recursive: true);
    }

    private static AcmeOrderStore.AcmeOrder Sample(string status = "pending") => new()
    {
        Domain = "example.test",
        Status = status,
        ProviderId = 1,
        Email = "admin@example.test",
        OrderUrl = "https://acme/order/1",
        AuthzUrl = "https://acme/authz/1",
        ChallengeUrl = "https://acme/chall/1",
        ChallengeToken = "tok",
        DnsRecordName = "_acme-challenge.example.test",
        DnsRecordValue = "val",
    };

    [Fact]
    public void Add_AssignsIdAndPendingStatus()
    {
        var o = _store.Add(Sample());
        Assert.Equal(1, o.Id);
        Assert.Equal("pending", o.Status);
        Assert.True(o.CreatedAt > 0);
        // 落盘可读回。
        Assert.Single(_store.Load());
    }

    [Fact]
    public void StateMachine_HappyPath_PendingToValid()
    {
        var o = _store.Add(Sample());
        o = _store.Update(o.Id, "pending", o with { Status = "ready" });
        o = _store.Update(o.Id, "ready", o with { Status = "processing" });
        o = _store.Update(o.Id, "processing", o with { Status = "valid", CertPath = "/x/fullchain.pem" });
        Assert.Equal("valid", _store.Get(o.Id)!.Status);
    }

    [Theory]
    [InlineData("pending", "processing")] // 跳级
    [InlineData("pending", "valid")]
    [InlineData("ready", "valid")]
    [InlineData("processing", "ready")] // 回退
    [InlineData("valid", "pending")] // 终态复活
    [InlineData("invalid", "ready")]
    public void StateMachine_IllegalTransition_Throws(string from, string to)
    {
        var o = _store.Add(Sample(status: from));
        // Add 强制 pending，直接构造 from≠pending 的场景需先流转。
        if (from != "pending")
        {
            if (from == "ready") _store.Update(o.Id, "pending", Sample() with { Status = "ready" });
            if (from == "processing") _store.Update(o.Id, "pending", Sample() with { Status = "ready" });
            if (from == "valid" || from == "invalid")
            {
                _store.Update(o.Id, "pending", Sample() with { Status = "ready" });
                _store.Update(o.Id, "ready", Sample() with { Status = "processing" });
            }
            if (from == "valid") _store.Update(o.Id, "processing", Sample() with { Status = "valid" });
            if (from == "invalid") _store.Update(o.Id, "processing", Sample() with { Status = "invalid" });
        }
        Assert.Throws<InvalidOperationException>(() =>
            _store.Update(o.Id, from, Sample(status: from) with { Status = to }));
    }

    [Fact]
    public void Update_WrongExpectedStatus_Throws()
    {
        var o = _store.Add(Sample());
        Assert.Throws<InvalidOperationException>(() =>
            _store.Update(o.Id, "ready", Sample() with { Status = "ready" }));
    }

    [Fact]
    public void Update_NonexistentOrder_Throws() =>
        Assert.Throws<InvalidOperationException>(() => _store.Update(999, "pending", Sample()));

    [Fact]
    public void UpdateAutodeploy_StoresConfigWithoutStateCheck()
    {
        var o = _store.Add(Sample());
        var updated = _store.UpdateAutodeploy(o.Id, true, "/var/www/site");
        Assert.True(updated!.AutodeployEnabled);
        Assert.Equal("/var/www/site", updated.DeployTargetDir);
        // pending 状态也能改配置（部署开关独立于状态机）。
        var again = _store.UpdateAutodeploy(o.Id, false, "");
        Assert.False(again!.AutodeployEnabled);
        Assert.Null(_store.UpdateAutodeploy(999, true, "/x"));
    }

    [Fact]
    public void CorruptedFile_TreatedAsEmpty()
    {
        var o = _store.Add(Sample());
        File.WriteAllText(_store.FilePath, "{not json");
        Assert.Empty(_store.Load());
        Assert.Null(_store.Get(o.Id));
        // 下次保存即重建。
        _store.Add(Sample());
        Assert.Single(_store.Load());
    }
}
