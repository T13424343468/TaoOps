# 编码 WP4 交活记录：计划任务脚本库（FR-B9-6）

- 日期：2026-11-29；提交：efc1774e（远端 ls-remote 核验一致）
- 范围：cron 页扩展「脚本库」——可复用片段列表 + 插入（PRD v0.5 / 契约 R1 cron 扩展行）

## 交付内容
- 被控端 cron 模块：ScriptsDir 脚本库；scripts_list / scripts_save（base64 内容，0700 落盘，名称消毒防路径穿越）/ scripts_get / scripts_delete / scripts_run（复用 FR-A6 运行日志管道，script- 前缀）。
- 中控：CronPolicy 脚本操作分级（查询 ReadOnly；保存/删除/运行 Operator；未知默认拒绝）；CronOpRequest 增 Content，key=value 通道 base64 防换行破坏。

## 实账
- Go 25 包全绿；cron 语句覆盖 82.1%（脚本操作主体 100%，剩余为不可移植文件系统错误臂）；dotnet 958/958 全绿（951→+7）。
- 实弹：scripts/testenv/cron-scripts-live-fire.sh 全链通过（保存→落盘 0700→真实 /bin/sh 执行→日志捕获真实输出→删除生效），证据为本记录 + 门控用例 TestCronScriptsLiveFire。
- 红账：crontab 二进制沙箱缺失，crontab 读写链路实弹与既有基线口径一致（单测桩覆盖），脚本库部分为真实文件系统实弹。

## 验收对照（PRD v0.5 FR-B9-6）
- 可复用脚本片段：保存/列表/读取/删除 ✅；插入（保存后经既有 cron add 以脚本路径建任务，运行日志可查）✅（运行链路实弹，建任务链路沿用既有单测口径）。
