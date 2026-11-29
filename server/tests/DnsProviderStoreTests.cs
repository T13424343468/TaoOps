using TaoOps.Server.Security;
using TaoOps.Server.Services.Acme;
using Xunit;

namespace TaoOps.Server.Tests;

/// <summary>FR-B6-1 DnsProviderStore 凭据加密落盘测试（口径同 S3TargetStore）。</summary>
public class DnsProviderStoreTests : IDisposable
{
    private readonly string _dir = Path.Combine(Path.GetTempPath(), "taoops-acme-dns-" + Guid.NewGuid().ToString("N"));
    private readonly byte[] _key;
    private readonly DnsProviderStore _store;

    public DnsProviderStoreTests()
    {
        Directory.CreateDirectory(_dir);
        _key = SecretCipher.LoadOrCreateKey(_dir);
        _store = new DnsProviderStore(_dir, _key);
    }

    public void Dispose() => Directory.Delete(_dir, recursive: true);

    [Fact]
    public void Add_EncryptsCredentialsAtRest()
    {
        var p = _store.Add("cf-main", "cloudflare", "cf-token-abc123", "");
        // 落盘文件不含明文凭据。
        var raw = File.ReadAllText(_store.FilePath);
        Assert.DoesNotContain("cf-token-abc123", raw);
        // Unseal 还原明文。
        var (ak, sk) = _store.Unseal(p);
        Assert.Equal("cf-token-abc123", ak);
        Assert.Equal("", sk);
    }

    [Fact]
    public void Add_AliyunRequiresSecretKey()
    {
        Assert.Throws<ArgumentException>(() => _store.Add("ali", "aliyun", "ak-only", ""));
        var p = _store.Add("ali", "aliyun", "my-ak", "my-sk");
        var (ak, sk) = _store.Unseal(p);
        Assert.Equal("my-ak", ak);
        Assert.Equal("my-sk", sk);
    }

    [Theory]
    [InlineData("", "cloudflare", "ak", "sk")] // 名称空
    [InlineData("x", "unknown", "ak", "sk")] // 提供商不支持
    [InlineData("x", "cloudflare", "", "sk")] // 凭据空
    [InlineData("x", "aliyun", "ak", "")] // 阿里云缺 SK
    public void Add_InvalidInput_Throws(string name, string type, string ak, string sk) =>
        Assert.Throws<ArgumentException>(() => _store.Add(name, type, ak, sk));

    [Fact]
    public void MaskAccessKey_ShowsPrefixOnly()
    {
        var p = _store.Add("cf", "cloudflare", "token-with-long-value", "");
        var mask = _store.MaskAccessKey(p);
        Assert.StartsWith("toke", mask);
        Assert.Contains("••••", mask);
        Assert.DoesNotContain("token-with-long-value", mask);
    }

    [Fact]
    public void MaskAccessKey_DecryptFailure_FallsBackToFullMask()
    {
        var p = _store.Add("cf", "cloudflare", "token-value", "");
        // 用错误密钥的 store 读 → 解密失败回退全掩码。
        var otherKey = System.Security.Cryptography.RandomNumberGenerator.GetBytes(32);
        var other = new DnsProviderStore(_dir, otherKey);
        Assert.Equal("••••", other.MaskAccessKey(p));
    }

    [Fact]
    public void Remove_DeletesOnlyTarget()
    {
        var a = _store.Add("a", "cloudflare", "ak-a", "");
        var b = _store.Add("b", "aliyun", "ak-b", "sk-b");
        Assert.True(_store.Remove(a.Id));
        Assert.False(_store.Remove(a.Id)); // 幂等删除
        Assert.False(_store.Remove(999));
        var rest = _store.Load();
        Assert.Single(rest);
        Assert.Equal(b.Id, rest[0].Id);
    }

    [Fact]
    public void SupportedProviders_MatchesB61Scope() =>
        Assert.Equal(["cloudflare", "aliyun", "tencent"], DnsProviderStore.SupportedProviders);

    [Fact]
    public void Load_CorruptedFile_FallsBackToEmpty()
    {
        // 损坏文件按空集容错（口径同 S3TargetStore）：不抛裸异常，下次保存即重建。
        File.WriteAllText(_store.FilePath, "{not valid json!!!");
        Assert.Empty(_store.Load());
        // 保存后文件重建，可正常读写。
        var p = _store.Add("rebuild", "cloudflare", "ak-1", "");
        Assert.Single(_store.Load());
        Assert.Equal("ak-1", _store.Unseal(p).AccessKey);
    }

    [Fact]
    public void Factory_CreatesTypedPlugins_WithDefaultHttp()
    {
        // 工厂三分支：按 providerType 构造对应插件（http 为 null 时内部新建 HttpClient）。
        var cf = DnsPluginFactory.Create(new DnsProviderStore.DnsProvider { Id = 1, ProviderType = "cloudflare" }, ("ak", ""));
        Assert.IsType<CloudflareDnsPlugin>(cf);
        var ali = DnsPluginFactory.Create(new DnsProviderStore.DnsProvider { Id = 2, ProviderType = "aliyun" }, ("ak", "sk"));
        Assert.IsType<AliyunDnsPlugin>(ali);
        var tc = DnsPluginFactory.Create(new DnsProviderStore.DnsProvider { Id = 3, ProviderType = "tencent" }, ("ak", "sk"));
        Assert.IsType<TencentDnsPlugin>(tc);
        Assert.Throws<ArgumentException>(() =>
            DnsPluginFactory.Create(new DnsProviderStore.DnsProvider { Id = 4, ProviderType = "nope" }, ("ak", "")));
    }
}
