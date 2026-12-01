# A 类跑批实弹证据（2026-12-01，run 46706480052）

工作流 `.github/workflows/a-class-batch-live.yml`，5 个并行 job 全部 success（全绿）。
本目录为各 job `/tmp` 实弹日志归档，已脱敏（themes 会话令牌替换为 `<REDACTED-TOKEN>`）；
`docs/reviews/live-fire-*.log` 为测试脚本自身落盘的逐项证据（随测试提交，未重复归档）。

## 五轮修红（红绿都报）

| 轮次 | run | 红项与处置 |
|---|---|---|
| Run1 | 46694268094 | 5 job 全卡兼容层：runner 无法穿越 0700 的 /root → `sudo chmod 711 /root`（0a9ae1d） |
| Run2 | 46694515097 | proxy 单测桩连坐实弹、apps/sftp/sshd/mail 权限链、acme 缓存路径 → 61db6cf |
| Run3 | 46696188584 | proxy 真缺陷（nginx -t 报缺 events 节，0ed0dd8）、sshd 探活 EPERM（d31b9d7）、mail 真缺陷（dovecot 2.4 移除 mail_location，d31b9d7） |
| Run4 | 46700067091 | sshd root 起靶后 pid/log 属主（f9038e5）、mail 版本探测未生效→双代配置块互试兜底（65b8378） |
| Run5 | 46706480052 | **5 job 全部 success（全绿）** |

## 真缺陷（实弹暴露，均已修复）

- proxy：`renderConfig` 缺 `events {}` 节，真实 `nginx -t` 拒绝配置（0ed0dd8）。
- mail：dovecot 2.4.2 移除 `mail_location` 设置，新增 `dovecotBlock24`（mail_driver/mail_path）+ 版本探测 + 双代配置块互试兜底（d31b9d7、65b8378）。

## 环境适配（非产品缺陷）

- runner 权限链：/root 0700、privsep、root 起靶属主、dpkg/postfix 需 root → 兼容层与 SUDO 臂。

## 本轮覆盖项（约 20 项）

webstack：webserver/proxy/sitesettings/pma；runtimes：runtime/projects/apps；
dbstack：pg-mongo/multidb；filesterm：files/search/share-batch/termrec/portfwd/sftp/sshd；
secmisc：sechard/geoip/cron-scripts/trends/themes/acme/mail。
销账口径见 `docs/真测矩阵-49项.md`。
