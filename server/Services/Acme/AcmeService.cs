using System.IO;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;

namespace TaoOps.Server.Services.Acme;

/// <summary>
/// ACME 签发编排（B6-1/B6-2 中控侧）：账号密钥持久化 → directory → newAccount →
/// newOrder → DNS-01 挑战（DNS 插件写 TXT）→ poll → finalize → 证书落盘 →
/// 自动部署（B6-2，autodeploy 开启时）。测试环境指向 pebble，生产指向 Let's Encrypt。
/// </summary>
public sealed class AcmeService
{
    public sealed class Options
    {
        /// <summary>ACME directory 地址（生产 Let's Encrypt；测试环境 pebble）。</summary>
        public string DirectoryUrl { get; init; } = "https://acme-v02.api.letsencrypt.org/directory";
        /// <summary>根证书地址（pebble：GET /root），签发后验链用；生产空。</summary>
        public string? RootCertUrl { get; init; }
        /// <summary>信任 ACME 端点自签证书（仅 pebble 测试环境）。</summary>
        public bool AcceptUntrustedCerts { get; init; }
        public int PollIntervalMs { get; init; } = 1000;
        public int PollTimeoutMs { get; init; } = 30000;
        /// <summary>插件工厂（默认按凭据构造真实 HTTP 插件；测试/实弹注入桩）。</summary>
        public Func<DnsProviderStore.DnsProvider, (string AccessKey, string SecretKey), IDnsPlugin>? PluginFactory { get; init; }
    }

    private readonly string _dataDir;
    private readonly AcmeOrderStore _orders;
    private readonly DnsProviderStore _providers;
    private readonly CertDeployService _deployer;
    private readonly Options _options;

    public AcmeService(string dataDir, AcmeOrderStore orders, DnsProviderStore providers,
        CertDeployService deployer, Options? options = null)
    {
        _dataDir = dataDir;
        _orders = orders;
        _providers = providers;
        _deployer = deployer;
        _options = options ?? new Options();
    }

    /// <summary>加载或生成账号密钥（dataDir/acme/account.key，跨进程幂等）。</summary>
    private AcmeAccount LoadAccount()
    {
        var dir = Path.Combine(_dataDir, "acme");
        Directory.CreateDirectory(dir);
        var path = Path.Combine(dir, "account.key");
        if (File.Exists(path)) return AcmeAccount.FromPem(File.ReadAllText(path));
        var account = AcmeAccount.Generate();
        File.WriteAllText(path, account.ExportPem());
        if (OperatingSystem.IsLinux() || OperatingSystem.IsMacOS())
            File.SetUnixFileMode(path, UnixFileMode.UserRead | UnixFileMode.UserWrite);
        return account;
    }

    private AcmeClient MakeClient(AcmeAccount account) =>
        new(_options.DirectoryUrl, account, _options.AcceptUntrustedCerts);

    private IDnsPlugin MakePlugin(DnsProviderStore.DnsProvider provider)
    {
        var creds = _providers.Unseal(provider);
        return _options.PluginFactory is not null
            ? _options.PluginFactory(provider, creds)
            : DnsPluginFactory.Create(provider, creds);
    }

    /// <summary>
    /// 创建并推进签发订单（全流程）：DNS-01 挑战写入 → 应答 → 轮询至 ready →
    /// finalize → valid → 证书落盘 →（autodeploy 开启时）部署。超时订单留在
    /// pending/ready，可经 <see cref="PollAsync"/> 续推。
    /// </summary>
    public async Task<AcmeOrderStore.AcmeOrder> IssueAsync(string domain, int providerId, string email,
        CancellationToken ct = default)
    {
        if (string.IsNullOrWhiteSpace(domain)) throw new ArgumentException("域名不能为空。");
        if (string.IsNullOrWhiteSpace(email)) throw new ArgumentException("联系邮箱不能为空。");
        var provider = _providers.Load().FirstOrDefault(p => p.Id == providerId)
            ?? throw new ArgumentException($"DNS 凭据 {providerId} 不存在。");

        var account = LoadAccount();
        var client = MakeClient(account);
        await client.NewAccountAsync(email, ct).ConfigureAwait(false);

        var orderRef = await client.NewOrderAsync(domain, ct).ConfigureAwait(false);
        if (orderRef.AuthorizationUrls.Count == 0)
            throw new InvalidOperationException("newOrder 未返回授权地址。");
        var authz = await client.GetAuthorizationAsync(orderRef.AuthorizationUrls[0], ct).ConfigureAwait(false);
        var challenge = authz.Challenges?.FirstOrDefault(c => c.Type == "dns-01")
            ?? throw new InvalidOperationException("授权对象缺少 dns-01 挑战。");

        var recordName = AcmeClient.Dns01RecordName(domain);
        var recordValue = AcmeClient.Dns01RecordValue(challenge.Token, account.Thumbprint());

        var order = _orders.Add(new AcmeOrderStore.AcmeOrder
        {
            Domain = domain,
            ProviderId = providerId,
            Email = email,
            OrderUrl = orderRef.OrderUrl,
            AuthzUrl = orderRef.AuthorizationUrls[0],
            ChallengeUrl = challenge.Url,
            ChallengeToken = challenge.Token,
            DnsRecordName = recordName,
            DnsRecordValue = recordValue,
        });

        // DNS-01：写 TXT → 应答挑战 → 轮询。
        var plugin = MakePlugin(provider);
        await plugin.SetTxtRecordAsync(recordName, recordValue, ct).ConfigureAwait(false);
        await client.AnswerChallengeAsync(challenge.Url, ct).ConfigureAwait(false);
        return await DriveAsync(order.Id, client, plugin, ct).ConfigureAwait(false);
    }

    /// <summary>推进既有订单（poll）：pending→ready→processing→valid→（部署）。返回最新订单。</summary>
    public async Task<AcmeOrderStore.AcmeOrder> PollAsync(int orderId, CancellationToken ct = default)
    {
        var order = _orders.Get(orderId) ?? throw new ArgumentException($"订单 {orderId} 不存在。");
        if (order.Status is "valid" or "invalid") return order;
        var provider = _providers.Load().FirstOrDefault(p => p.Id == order.ProviderId)
            ?? throw new InvalidOperationException($"订单 {orderId} 的 DNS 凭据 {order.ProviderId} 已被删除。");
        var account = LoadAccount();
        var client = MakeClient(account);
        await client.NewAccountAsync(order.Email, ct).ConfigureAwait(false);
        var plugin = MakePlugin(provider);
        return await DriveAsync(orderId, client, plugin, ct).ConfigureAwait(false);
    }

    private async Task<AcmeOrderStore.AcmeOrder> DriveAsync(int orderId, AcmeClient client,
        IDnsPlugin plugin, CancellationToken ct)
    {
        var order = _orders.Get(orderId)!;
        try
        {
            // pending → ready：轮询授权状态（pebble VA 校验 TXT）。
            if (order.Status == "pending")
            {
                await WaitAuthzValidAsync(client, order, ct).ConfigureAwait(false);
                order = _orders.Update(orderId, "pending", order with { Status = "ready" });
            }

            // ready → processing：finalize（CSR）。
            if (order.Status == "ready")
            {
                var (csrDer, keyPem) = BuildCsr(order.Domain);
                await client.FinalizeAsync(GetFinalizeUrl(client, order.OrderUrl), csrDer, ct).ConfigureAwait(false);
                order = _orders.Update(orderId, "ready", order with
                {
                    Status = "processing",
                    KeyPath = KeyPathFor(orderId),
                });
                Directory.CreateDirectory(CertDir(orderId));
                await File.WriteAllTextAsync(order.KeyPath, keyPem, ct).ConfigureAwait(false);
            }

            // processing → valid：轮询订单状态，下载证书落盘。
            if (order.Status == "processing")
            {
                var certUrl = await WaitOrderValidAsync(client, order, ct).ConfigureAwait(false);
                var certPem = await client.DownloadCertificateAsync(certUrl, ct).ConfigureAwait(false);
                var certPath = CertPathFor(orderId);
                Directory.CreateDirectory(CertDir(orderId));
                await File.WriteAllTextAsync(certPath, certPem, ct).ConfigureAwait(false);
                order = _orders.Update(orderId, "processing", order with
                {
                    Status = "valid",
                    CertPath = certPath,
                });
                await client.GetRootCertificateAsync(_options.RootCertUrl, ct).ConfigureAwait(false);
            }

            // valid：B6-2 自动部署（开关开启时）。
            if (order.Status == "valid" && order.AutodeployEnabled && !string.IsNullOrEmpty(order.DeployTargetDir))
            {
                order = await DeployAsync(order, ct).ConfigureAwait(false);
            }
            return order;
        }
        catch (Exception ex) when (ex is not OperationCanceledException)
        {
            // 失败转 invalid（终态），错误信息入账；已 valid 的订单不受影响。
            var current = _orders.Get(orderId)!;
            if (current.Status is not ("valid" or "invalid"))
                _orders.Update(orderId, current.Status, current with { Status = "invalid", Error = ex.Message });
            throw;
        }
    }

    private async Task WaitAuthzValidAsync(AcmeClient client, AcmeOrderStore.AcmeOrder order, CancellationToken ct)
    {
        var deadline = DateTime.UtcNow.AddMilliseconds(_options.PollTimeoutMs);
        while (true)
        {
            var authz = await client.GetAuthorizationAsync(order.AuthzUrl, ct).ConfigureAwait(false);
            if (authz.Status == "valid") return;
            if (authz.Status == "invalid")
                throw new InvalidOperationException("DNS-01 挑战验证失败（authz invalid）。");
            if (DateTime.UtcNow > deadline)
                throw new TimeoutException("等待 DNS-01 挑战验证超时（订单留在 pending，可重试 poll）。");
            await Task.Delay(_options.PollIntervalMs, ct).ConfigureAwait(false);
        }
    }

    private async Task<string> WaitOrderValidAsync(AcmeClient client, AcmeOrderStore.AcmeOrder order, CancellationToken ct)
    {
        var deadline = DateTime.UtcNow.AddMilliseconds(_options.PollTimeoutMs);
        while (true)
        {
            var body = await client.PollOrderAsync(order.OrderUrl, ct).ConfigureAwait(false);
            if (body.Status == "valid" && !string.IsNullOrEmpty(body.Certificate)) return body.Certificate!;
            if (body.Status == "invalid") throw new InvalidOperationException("finalize 后订单 invalid。");
            if (DateTime.UtcNow > deadline)
                throw new TimeoutException("等待签发完成超时（订单留在 processing，可重试 poll）。");
            await Task.Delay(_options.PollIntervalMs, ct).ConfigureAwait(false);
        }
    }

    private string GetFinalizeUrl(AcmeClient client, string orderUrl)
    {
        // finalize 地址在 newOrder 响应里；订单创建时已存 OrderUrl，这里从订单体重新拉取。
        // 简化：DriveAsync 在 ready 阶段重新 poll 一次订单体拿 finalize 地址。
        var body = client.PollOrderAsync(orderUrl).GetAwaiter().GetResult();
        return body.Finalize ?? throw new InvalidOperationException("订单响应缺少 finalize 地址。");
    }

    /// <summary>生成 CSR（RSA-2048，CN=域名，SAN=DNS 域名）与私钥 PEM。</summary>
    public static (byte[] CsrDer, string KeyPem) BuildCsr(string domain)
    {
        using var rsa = RSA.Create(2048);
        var req = new CertificateRequest($"CN={domain}", rsa, HashAlgorithmName.SHA256,
            RSASignaturePadding.Pkcs1);
        var san = new SubjectAlternativeNameBuilder();
        san.AddDnsName(domain);
        req.CertificateExtensions.Add(san.Build());
        req.CertificateExtensions.Add(new X509BasicConstraintsExtension(false, false, 0, true));
        return (req.CreateSigningRequest(), rsa.ExportPkcs8PrivateKeyPem());
    }

    /// <summary>部署（B6-2）：读签发产物 → CertDeployService 备份/写入/校验/回滚 → 结果入账。</summary>
    public async Task<AcmeOrderStore.AcmeOrder> DeployAsync(AcmeOrderStore.AcmeOrder order, CancellationToken ct = default)
    {
        var certPem = await File.ReadAllTextAsync(order.CertPath, ct).ConfigureAwait(false);
        var keyPem = await File.ReadAllTextAsync(order.KeyPath, ct).ConfigureAwait(false);
        var result = _deployer.Deploy(certPem, keyPem, order.DeployTargetDir);
        var current = _orders.Get(order.Id)!;
        return _orders.UpdateAutodeploy(order.Id, current.AutodeployEnabled, current.DeployTargetDir,
            result.Success
                ? $"deployed: {result.CertPath}"
                : $"failed: {result.Error}")!;
    }

    private string CertDir(int orderId) => Path.Combine(_dataDir, "acme", "certs", orderId.ToString());
    private string CertPathFor(int orderId) => Path.Combine(CertDir(orderId), "fullchain.pem");
    private string KeyPathFor(int orderId) => Path.Combine(CertDir(orderId), "privkey.pem");
}
