# WP10 交活记录：通知渠道 B10-1（FR-B10-1）

- 日期：2026-11-29；承担：本体（分身额度满 tree_node_limit_exceeded，按降级链本体顶上）。
- 提交：见 git log（本文件随交活提交）；署名 taoops-dev <taoops@local>。

## 交付内容
- NotifyTemplateEngine（新）：模板变量渲染（{{title}}/{{level}}/{{source}}/{{node}}/{{detail}}/{{time}}），已知变量缺失安全降级空串、未知占位符原样保留、畸形括号不抛异常；载荷组装保留结构化字段（title/source/level/node_id/detail/time），UTF-8 原样序列化。
- 渠道类型：PushChannel 增 type（webhook|log，未知按 webhook）与 template 字段；log 渠道为零成本兜底（不外发、免 SSRF、落本地推送日志 url=(log)）。
- 端点：/api/push/channels 支持 type/template；log 渠道免 SSRF 校验；/api/push/test 对 log 渠道免 SSRF（实弹抓到缺陷后修复）。
- 兼容：既有 FR-A20 渠道（无 type 字段）按 webhook 处理，行为不变。

## 测试实账
- dotnet 1038/1038 全绿（1027 → +11：NotifyTemplateEngineTests 8 + PushChannelTypeTests 3）。
- Go 全仓全绿（GO-EXIT=0，本包无 Go 改动，回归确认）。

## 实弹
- docs/reviews/live-fire-push-20261129-193305.log：真实 HTTP 全链 10 项 PASS，终判 LIVE-FIRE-OK。
  bootstrap→登录→建 log 渠道（模板落盘核验）→SSRF 守卫拒非白名单 webhook（400）→/api/push/test 触发 log 渠道→推送日志落盘（ok=true、url=(log)）→渠道列表 type/template 持久化核验→删渠道。
- 实弹抓到并修复真缺陷：/api/push/test 对 log 渠道做 SSRF 校验，空 URL 被拒 400；修复后 log 渠道测试推送 200。
- 受限如实标注：webhook 外发未实弹（无外部端点资源，资源依赖四项之一待老板提供）；载荷渲染与 SSRF 拒绝已单测+实弹覆盖。

## 红账
- 实弹脚本前几跑因端口被 WP9 残留服务占用、启动方式（TAOOPS_INSECURE=1）与鉴权头（Bearer 非 cookie）踩坑，修正后全过，过程留档脚本内。
- ro token 元数据可见性（WP9 遗留）仍待老板拍板，与本包无关。
