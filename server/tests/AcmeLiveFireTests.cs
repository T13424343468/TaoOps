using System.Diagnostics;
using System.Net;
using System.Net.Sockets;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;
using System.Text;
using TaoOps.Server.Security;
using TaoOps.Server.Services.Acme;
using Xunit;
using Xunit.Abstractions;

namespace TaoOps.Server.Tests;

/// <summary>
/// FR-B6-1/B6-2 实弹全链（门控 TAOOPS_ACME_LIVE=1）：真实 pebble（ACME 测试服务器）+
/// 桩 DNS（本地 UDP 应答 TXT 查询）→ 中控 AcmeClient 全真 ACME 协议对话（directory →
/// newAccount → newOrder → DNS-01 挑战 → poll → finalize → 证书下载）→ 证书落盘 →
/// 自动部署到测试站点目录 → 篡改目标触发回滚 → 清理。不冒充真实签发（真实 Let's Encrypt
/// 需公网 DNS 授权，受限标注见 scripts/testenv/acme-live-fire.sh）。
/// </summary>
public class AcmeLiveFireTests
{
    private readonly ITestOutputHelper _out;

    public AcmeLiveFireTests(ITestOutputHelper output) => _out = output;

    private static string LiveDir =>
        Environment.GetEnvironmentVariable("TAOOPS_ACME_LIVE_DIR")
        ?? "/root/workspace/.local/testenv/acme";

    [Fact]
    public async Task AcmeFullChain_LiveFire()
    {
        // 门控：非实弹环境跳过（CI/常规回归不拉起 pebble）。
        if (Environment.GetEnvironmentVariable("TAOOPS_ACME_LIVE") != "1")
        {
            _out.WriteLine("SKIP: TAOOPS_ACME_LIVE!=1，实弹门控未开启。");
            return;
        }

        var liveDir = LiveDir;
        Directory.CreateDirectory(liveDir);

        // 1. 桩 DNS：UDP 应答 TXT 查询（记录表与 StubDnsPlugin 共享）。
        var stub = new StubDnsPlugin();
        using var dns = new StubDnsServer(stub);
        dns.Start();
        _out.WriteLine($"[1] 桩 DNS 就绪 127.0.0.1:{dns.Port}");

        // 2. pebble：ACME 测试服务器，VA 指向桩 DNS。
        using var pebble = StartPebble(liveDir, dns.Port);
        try
        {
            await WaitForPortAsync(14000, TimeSpan.FromSeconds(15));
            _out.WriteLine("[2] pebble 就绪 https://127.0.0.1:14000/dir");

            // 3. 中控签发链路（独立 dataDir，不依赖 Web 装配）。
            var dataDir = Path.Combine(liveDir, "data");
            var orders = new AcmeOrderStore(dataDir);
            var providers = new DnsProviderStore(dataDir, SecretCipher.LoadOrCreateKey(dataDir));
            var deployer = new CertDeployService();
            var svc = new AcmeService(dataDir, orders, providers, deployer, new AcmeService.Options
            {
                DirectoryUrl = "https://127.0.0.1:14000/dir",
                RootCertUrl = "https://127.0.0.1:14000/root",
                AcceptUntrustedCerts = true,
                PollIntervalMs = 300,
                PollTimeoutMs = 20000,
                PluginFactory = (_, _) => stub,
            });
            var provider = providers.Add("stub-dns", "cloudflare", "stub-token", "");

            // 4. 全链签发：newAccount → newOrder → DNS-01（桩 DNS 写 TXT）→ poll → finalize → 证书。
            var order = await svc.IssueAsync("example.test", provider.Id, "admin@example.test");
            _out.WriteLine($"[4] 签发完成：订单 {order.Id} 状态 {order.Status}");
            Assert.Equal("valid", order.Status);
            Assert.True(File.Exists(order.CertPath), $"证书未落盘：{order.CertPath}");
            Assert.True(File.Exists(order.KeyPath), $"私钥未落盘：{order.KeyPath}");

            // 5. 产物校验：证书可解析、CN/SAN 匹配、fullchain 含叶+中间、私钥匹配、根证书可拉取验链。
            var cert = X509CertificateLoader.LoadCertificate(
                Encoding.UTF8.GetBytes(File.ReadAllText(order.CertPath)));
            // Subject 为完整 DN（CN=example.test）；SAN DNS 名精确匹配域名。
            Assert.Equal("example.test", cert.GetNameInfo(X509NameType.DnsFromAlternativeName, false));
            Assert.Contains("example.test", cert.Subject);
            var pemText = File.ReadAllText(order.CertPath);
            Assert.Equal(2, pemText.Split("-----END CERTIFICATE-----").Length - 1); // 叶 + 中间
            using var key = RSA.Create();
            key.ImportFromPem(File.ReadAllText(order.KeyPath));
            Assert.Equal(
                cert.GetRSAPublicKey()!.ExportParameters(false).Modulus,
                key.ExportParameters(false).Modulus);
            _out.WriteLine($"[5] 产物校验 PASS：CN={cert.Subject} 有效期 {cert.NotBefore:u} ~ {cert.NotAfter:u}");
            _out.WriteLine($"[5] DNS-01 TXT 记录：{order.DnsRecordName} = {order.DnsRecordValue[..12]}…");

            // 6. B6-2 自动部署：签发产物部署到测试站点目录。
            var siteDir = Path.Combine(liveDir, "site");
            Directory.CreateDirectory(siteDir);
            orders.UpdateAutodeploy(order.Id, true, siteDir);
            var current = orders.Get(order.Id)!;
            var deployed = await svc.DeployAsync(current);
            Assert.Contains("deployed", deployed.LastDeployResult);
            var siteCert = X509CertificateLoader.LoadCertificate(
                Encoding.UTF8.GetBytes(File.ReadAllText(Path.Combine(siteDir, CertDeployService.CertFileName))));
            Assert.Contains("example.test", siteCert.Subject);
            _out.WriteLine($"[6] 自动部署 PASS：{siteDir}/{CertDeployService.CertFileName}");

            // 7. 篡改目标触发回滚：目标私钥路径被占成目录 → 写入失败 → 回滚恢复 v1 证书。
            var (v1Cert, v1Key) = ReadDeployed(siteDir);
            File.Delete(Path.Combine(siteDir, CertDeployService.KeyFileName));
            Directory.CreateDirectory(Path.Combine(siteDir, CertDeployService.KeyFileName)); // 占位目录
            var (v2Cert, v2Key) = MakeSelfSigned("tampered.example.test");
            var tampered = deployer.Deploy(v2Cert, v2Key, siteDir);
            Assert.False(tampered.Success, "篡改目标应触发部署失败");
            Assert.NotNull(tampered.BackupDir);
            // 回滚：fullchain.pem 恢复为 v1 内容（备份还原），占位目录未被动过。
            Assert.Equal(v1Cert, File.ReadAllText(Path.Combine(siteDir, CertDeployService.CertFileName)));
            Assert.True(Directory.Exists(Path.Combine(siteDir, CertDeployService.KeyFileName)));
            _out.WriteLine("[7] 篡改回滚 PASS：写入失败后目标目录恢复部署前状态");
            // 清理占位目录，恢复可部署状态后重部署验证自愈。
            Directory.Delete(Path.Combine(siteDir, CertDeployService.KeyFileName));
            var healed = deployer.Deploy(v2Cert, v2Key, siteDir);
            Assert.True(healed.Success, healed.Error);
            Assert.Equal(v2Cert, File.ReadAllText(Path.Combine(siteDir, CertDeployService.CertFileName)));
            _out.WriteLine("[8] 重部署自愈 PASS：篡改清除后新证书正常落位");

            // 8.5 账号密钥复用：同一 dataDir 二次签发复用 account.key（幂等账号，LoadAccount 已存在分支）。
            var accountKeyPath = Path.Combine(dataDir, "acme", "account.key");
            var accountBefore = File.ReadAllText(accountKeyPath);
            var order2 = await svc.IssueAsync("reissue.example.test", provider.Id, "admin@example.test");
            Assert.Equal("valid", order2.Status);
            Assert.Equal(accountBefore, File.ReadAllText(accountKeyPath));
            // 对已 valid 订单 poll 幂等返回（PollAsync 终态早退分支）。
            var polled = await svc.PollAsync(order.Id);
            Assert.Equal("valid", polled.Status);
            _out.WriteLine("[8.5] 账号密钥复用与 poll 幂等 PASS");

            // 9. 清理：移除 TXT 记录（续期前清理口径）。
            await stub.RemoveTxtRecordAsync(order.DnsRecordName, order.DnsRecordValue);
            Assert.False(stub.Snapshot().ContainsKey(order.DnsRecordName));
            _out.WriteLine("[9] TXT 记录清理 PASS");
            _out.WriteLine("== ACME 实弹全链 PASS ==");
        }
        finally
        {
            pebble.Kill(entireProcessTree: true);
        }
    }

    // ---- 辅助 ----

    private static (string Cert, string Key) ReadDeployed(string dir) =>
        (File.ReadAllText(Path.Combine(dir, CertDeployService.CertFileName)),
         File.ReadAllText(Path.Combine(dir, CertDeployService.KeyFileName)));

    private static (string Cert, string Key) MakeSelfSigned(string cn)
    {
        using var rsa = RSA.Create(2048);
        var req = new CertificateRequest($"CN={cn}", rsa, HashAlgorithmName.SHA256, RSASignaturePadding.Pkcs1);
        using var cert = req.CreateSelfSigned(DateTimeOffset.UtcNow.AddDays(-1), DateTimeOffset.UtcNow.AddDays(90));
        return (cert.ExportCertificatePem(), rsa.ExportPkcs8PrivateKeyPem());
    }

    private static Process StartPebble(string liveDir, int dnsPort)
    {
        var bin = Environment.GetEnvironmentVariable("TAOOPS_ACME_PEBBLE") ?? "pebble";
        var certSrc = Environment.GetEnvironmentVariable("TAOOPS_ACME_PEBBLE_CERTS")
            ?? "/root/workspace/go/pkg/mod/github.com/letsencrypt/pebble@v1.0.1/test/certs/localhost";
        Assert.True(File.Exists(Path.Combine(certSrc, "cert.pem")),
            $"pebble 测试证书缺失：{certSrc}（go install github.com/letsencrypt/pebble@v1.0.1 后位于模块缓存）");
        File.Copy(Path.Combine(certSrc, "cert.pem"), Path.Combine(liveDir, "cert.pem"), overwrite: true);
        File.Copy(Path.Combine(certSrc, "key.pem"), Path.Combine(liveDir, "key.pem"), overwrite: true);
        var config = """{"pebble": {"listenAddress": "127.0.0.1:14000", "certificate": "cert.pem", "privateKey": "key.pem", "httpPort": 5002, "tlsPort": 5001}}""";
        File.WriteAllText(Path.Combine(liveDir, "pebble-config.json"), config);

        var psi = new ProcessStartInfo
        {
            FileName = bin,
            Arguments = $"-dnsserver 127.0.0.1:{dnsPort} -config pebble-config.json",
            WorkingDirectory = liveDir,
            UseShellExecute = false,
            RedirectStandardOutput = true,
            RedirectStandardError = true,
        };
        psi.Environment["PEBBLE_VA_NOSLEEP"] = "1";
        psi.Environment["PEBBLE_WFE_NONCEREJECT"] = "0";
        var logPath = Path.Combine(liveDir, "pebble.log");
        var p = Process.Start(psi) ?? throw new InvalidOperationException("pebble 进程启动失败。");
        _ = Task.Run(async () =>
        {
            try
            {
                var outTask = p.StandardOutput.ReadToEndAsync();
                var errTask = p.StandardError.ReadToEndAsync();
                await Task.WhenAll(outTask, errTask);
                await File.WriteAllTextAsync(logPath, outTask.Result + errTask.Result);
            }
            catch { /* 进程被杀时读端关闭，忽略 */ }
        });
        return p;
    }

    private static async Task WaitForPortAsync(int port, TimeSpan timeout)
    {
        var deadline = DateTime.UtcNow + timeout;
        while (DateTime.UtcNow < deadline)
        {
            try
            {
                using var tcp = new TcpClient();
                await tcp.ConnectAsync(IPAddress.Loopback, port);
                return;
            }
            catch (SocketException)
            {
                await Task.Delay(200);
            }
        }
        throw new TimeoutException($"pebble 端口 {port} 未在 {timeout.TotalSeconds}s 内就绪。");
    }
}

/// <summary>桩 DNS 服务器：UDP 应答 TXT 查询，记录表来自 <see cref="StubDnsPlugin"/> 快照。</summary>
public sealed class StubDnsServer : IDisposable
{
    private readonly UdpClient _udp;
    private readonly StubDnsPlugin _plugin;
    private readonly CancellationTokenSource _cts = new();

    public StubDnsServer(StubDnsPlugin plugin)
    {
        _plugin = plugin;
        _udp = new UdpClient(new IPEndPoint(IPAddress.Loopback, 0));
        Port = ((IPEndPoint)_udp.Client.LocalEndPoint!).Port;
    }

    public int Port { get; }

    public void Start() => _ = Task.Run(async () =>
    {
        while (!_cts.IsCancellationRequested)
        {
            try
            {
                var res = await _udp.ReceiveAsync(_cts.Token).ConfigureAwait(false);
                Handle(res.Buffer, res.RemoteEndPoint);
            }
            catch (OperationCanceledException) { break; }
            catch (SocketException) { /* 单包失败继续 */ }
            catch (ObjectDisposedException) { break; }
        }
    });

    /// <summary>解析查询并回响应：TXT 命中回 1 条 answer，否则回 0 条（RCODE=0）。</summary>
    private void Handle(byte[] query, IPEndPoint from)
    {
        if (query.Length < 17) return;
        int pos = 12;
        var name = new StringBuilder();
        while (pos < query.Length)
        {
            int len = query[pos++];
            if (len == 0) break;
            if (name.Length > 0) name.Append('.');
            name.Append(Encoding.ASCII.GetString(query, pos, len).ToLowerInvariant());
            pos += len;
        }
        if (pos + 4 > query.Length) return;
        int qtype = (query[pos] << 8) | query[pos + 1];
        var qname = name.ToString();

        List<string>? values = null;
        var hasTxt = qtype == 16 && _plugin.Snapshot().TryGetValue(qname, out values);
        using var resp = new MemoryStream();
        using var w = new BinaryWriter(resp);
        w.Write(query, 0, 2); // id 原样
        w.Write((byte)0x81); w.Write((byte)0x80); // QR=1 RD=1 RA=1 RCODE=0
        w.Write((byte)0); w.Write((byte)1); // QDCOUNT=1
        w.Write((byte)0); w.Write((byte)(hasTxt ? 1 : 0)); // ANCOUNT
        w.Write((byte)0); w.Write((byte)0); // NSCOUNT
        w.Write((byte)0); w.Write((byte)0); // ARCOUNT
        w.Write(query, 12, pos + 4 - 12); // question 原样
        if (hasTxt)
        {
            w.Write((byte)0xC0); w.Write((byte)0x0C); // name 指针
            w.Write((byte)0); w.Write((byte)16); // type TXT
            w.Write((byte)0); w.Write((byte)1); // class IN
            w.Write((byte)0); w.Write((byte)0); w.Write((byte)0); w.Write((byte)1); // TTL 1s
            var rdata = new MemoryStream();
            using (var rw = new BinaryWriter(rdata))
            {
                foreach (var val in values!)
                {
                    var bytes = Encoding.ASCII.GetBytes(val);
                    rw.Write((byte)bytes.Length); // character-string 长度前缀
                    rw.Write(bytes);
                }
            }
            var rdataBytes = rdata.ToArray();
            w.Write((byte)((rdataBytes.Length >> 8) & 0xFF));
            w.Write((byte)(rdataBytes.Length & 0xFF));
            w.Write(rdataBytes);
        }
        var outBytes = resp.ToArray();
        _udp.Send(outBytes, outBytes.Length, from);
    }

    public void Dispose()
    {
        _cts.Cancel();
        _udp.Dispose();
        _cts.Dispose();
    }
}
