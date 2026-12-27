# 控制面和终端协议 v1

## 状态及恢复边界

一个进程管理一个数据目录，启动时持有 `flock`。SQLite 使用 enlite 的单连接、WAL、`synchronous=FULL`；Ent 只记录期望配置，不把 running、连接 ID 或实时内存写成可恢复事实。单机互斥锁串行化配置变更、预算核算和启动检查。`GET /api/v1/instances` 在同一把锁下返回 `instances`、`settings`、`images`（本地名列表）、`image_info`（按本地名索引的架构、内置标识与可用的来源、摘要）、预算和平台能力，`running` 来自当前进程中已完成启动检查的客机表，并非持续健康探测。重启只重新启动勾选自启的实例。

- 管理 API 使用会话 Cookie 或 `Authorization: Bearer …`。`POST /api/v1/login` 换取会话，`POST /api/v1/logout` 撤销。网关密钥仅用于可信登录钩子。WebSocket 也校验同源。
- `POST /api/v1/instances` 创建配置，随后 `POST /api/v1/instances/{id}/start` 启动。两者有意分开：创建成功但启动失败时保留配置，可以修正后启动。按 ID 操作，不用可重命名的显示名寻址。`DELETE /api/v1/instances/{id}` 只允许已停止实例。
- 动作 `start`、`stop` 幂等，`restart` 不是；`autostart`、`manual` 只改变下次启动策略。连接断开意味着结果未知。Web/CLI 刷新列表，按 ID、`running` 和启动时间核验结果，不自动重放 restart、exec、创建或终端输入。`POST …/{id}/exec` 使用 JSON argv 数组，限时 30 秒，输出上限配置 1 MiB；返回独立 base64 stdout、stderr 及退出码。CLI 本地失败使用 125。
- `PUT /api/v1/settings` 提交完整设置，`PUT /api/v1/instances/{id}` 提交已停止实例的新配置，均需上次读取的 `revision`。旧版本返回 409，刷新后人工合并。下调预算不得低于已分配量或默认内存。工作空间的默认值由 Web 创建表单复制，API 创建时请显式指定配置。

## Linux 实例账户

- `POST` / `PUT` 实例配置支持 `username` 和只写的 `password`。Web 创建默认显式传 `root`。API 创建省略用户名或显式传空表示沿用镜像的 `USER`；更新省略用户名保留当前设置，兼容旧客户端。非空用户名须匹配 `^[a-z_][a-z0-9_-]{0,31}$`。
- 设置密码时须同时指定非空用户名，最多 128 字节，不接受换行、回车或 NUL。更新时省略密码表示保留，显式空串恢复镜像默认值；用户名或镜像变化会自动丢弃旧哈希。响应只有 `username`、`has_password`，不返回密码或哈希。
- 控制面将随机盐 SHA-512 crypt 哈希与配置一同写入 SQLite。每次冷启动先在临时系统层准备账户，通过标准输入向客机内 `chpasswd -e` 传入哈希，然后验证该身份能启动 shell 并写工作区。密码不用于控制面鉴权；认证和授权仍由访问密钥或懒猫网关提供。

## 镜像传输

1. `POST /api/v1/images/{name}/pull` 接收 `{"reference":"debian:stable","platform":"linux/amd64"}`，立即返回 202 和任务 `id`。`platform` 可选 `linux/arm64`、`linux/amd64`，省略或空串为自动，优先 ARM64。`settings.hub_mirror` 仅替换 Docker Hub；开始任务时读取一次。仓库请求、令牌服务与重定向都受公网 HTTPS 策略约束。多架构清单先选定子清单摘要，再按摘要下载并核对平台。
2. `GET /api/v1/pulls/{id}` 返回 `id`、本地 `name`、归档写入 `bytes`、`state`（`pulling` → `converting` → `ready`，失败或取消为 `failed` 并返回 `error`）。`DELETE /api/v1/pulls/{id}` 请求取消，已经发布的镜像不会删除。任务限时 10 分钟，转换期间取消可能要等转换结束。只在内存中保留最近 16 个任务；服务重启或任务过期后查镜像列表核实结果。
3. Web 的「拉取并启动」依次等待镜像就绪、创建和启动。关闭浏览器不会中止已提交的拉取，也不保证继续创建或启动。连接异常时不重放写请求。离线导入 `POST /api/v1/images/{name}?platform=linux%2Famd64` 接收原始 tar，转换完成才返回 204。
4. 拉取和上传共用单个传输名额（忙时 409），归档最多 512 MiB。传输与转换不占用实例管理锁。归档、转换缓存和镜像元数据在同一文件系统内重命名发布，重启扫描已发布目录并回收中断的临时目录。v0.1.0 无元数据的镜像按原 ARM64 读取。镜像损坏或缺失时拒绝启动，不静默切换。`DELETE /api/v1/images/{name}` 先检查引用，再移出目录并清理。文件、SQLite 和运行内存之间没有跨介质事务；定期停服备份整个目录。

## WebSocket 与流控

`GET /api/v1/instances/{id}/terminal` Upgrade。帧定义以 [Buf schema](../proto/tinybox/v1/terminal.proto) 为准。每条二进制消息承载一个 protobuf，不拼接 JSON，不对用户输入做命令行插值。新字段使用新编号，废弃编号不得复用。

1. 10 秒内发送 `Attach(size,session_id,offset)`。新会话 ID 为空、偏移 0，创建客机 `/bin/sh -i` PTY。每次启动最多 8 个会话，每个会话同一时刻只接受一个连接。服务返回 `Ready(session_id,offset)`，会话 ID 不代替身份认证。
2. `Output(offset,data)` 使用未压缩字节偏移，单块至多 16 KiB。客户端按序消费并发送 `Consumed`（下一字节位置）。Web 在 xterm 写入回调中确认，Go 客户端按读取进度确认。拒绝回退或超出已发送数据的 ACK。未确认窗口 64 KiB，服务保存最近 256 KiB；在线慢消费者最终阻塞 PTY 写入，不无限分配内存。输入与 `Resize` 单独有界排队，队列满时结束连接。
3. 每 20 秒 ping，10 秒超时。非正常断线保留会话 120 秒。Web 用原 ID 和已消费位置重新附着；离线时只保留最近的输出，`Ready.offset` 跳过被裁剪的字节时明确提示。偏移超前、重复附着、会话过期均拒绝。不会把旧输入自动注入新 shell。
4. `End` 表示结束或协议错误。主动正常关闭（1000）、注销、停机或重启释放当前连接，过期会话不可跨启动恢复。这里的恢复不是持久日志，也不保证按键或 shell 命令 exactly-once。
