# 控制面和终端协议 v1

## 状态及恢复边界

一个进程管理一个数据目录，启动时持有 `flock`。SQLite 使用 enlite 的单连接、WAL、`synchronous=FULL`；Ent 只记录期望配置，不把 running、连接 ID 或实时内存写成可恢复事实。单机互斥锁串行化配置变更、预算核算和启动检查。`GET /api/v1/instances` 在同一把锁下返回 `instances`、`settings`、`images`、预算和平台能力，`running` 来自当前进程中已完成启动检查的客机表，并非持续健康探测。重启只重新启动勾选自启的实例。

- 管理 API 使用会话 Cookie 或 `Authorization: Bearer …`。`POST /api/v1/login` 换取会话，`POST /api/v1/logout` 撤销。网关密钥仅用于可信登录钩子。WebSocket 也校验同源。
- `POST /api/v1/instances` 创建配置，随后 `POST /api/v1/instances/{id}/start` 启动。两者有意分开：创建成功但启动失败时保留配置，可以修正后启动。按 ID 操作，不用可重命名的显示名寻址。`DELETE /api/v1/instances/{id}` 只允许已停止实例。
- 动作 `start`、`stop` 幂等，`restart` 不是；`autostart`、`manual` 只改变下次启动策略。连接断开意味着结果未知。Web/CLI 刷新列表，按 ID、`running` 和启动时间核验结果，不自动重放 restart、exec、创建或终端输入。`POST …/{id}/exec` 使用 JSON argv 数组，限时 30 秒，输出上限配置 1 MiB；返回独立 base64 stdout、stderr 及退出码。CLI 本地失败使用 125。
- `PUT /api/v1/settings` 提交完整设置，`PUT /api/v1/instances/{id}` 提交已停止实例的新配置，均需上次读取的 `revision`。旧版本返回 409，刷新后人工合并。下调预算不得低于已分配量或默认内存。工作空间的默认值由 Web 创建表单复制，API 创建时请显式指定配置。
- `POST /api/v1/images/{name}` 请求体是原始 tar，不能传主机路径。一次只转换一个镜像，上传和转换不阻塞其他实例操作。完整目录在同一文件系统内重命名后才对实例可见，重启扫描已发布目录并回收中断的临时目录；损坏或缺失时拒绝启动，不静默切换镜像。`DELETE /api/v1/images/{name}` 先检查引用，再移出目录并清理。文件、SQLite 和运行内存之间不存在跨介质事务；定期停服备份整个目录。

## WebSocket 与流控

`GET /api/v1/instances/{id}/terminal` Upgrade。帧定义以 [Buf schema](../proto/tinybox/v1/terminal.proto) 为准。每条二进制消息承载一个 protobuf，不拼接 JSON，不对用户输入做命令行插值。新字段使用新编号，废弃编号不得复用。

1. 10 秒内发送 `Attach(size,session_id,offset)`。新会话 ID 为空、偏移 0，创建客机 `/bin/sh -i` PTY。每次启动最多 8 个会话，每个会话同一时刻只接受一个连接。服务返回 `Ready(session_id,offset)`，会话 ID 不代替身份认证。
2. `Output(offset,data)` 使用未压缩字节偏移，单块至多 16 KiB。客户端按序消费并发送 `Consumed`（下一字节位置）。Web 在 xterm 写入回调中确认，Go 客户端按读取进度确认。拒绝回退或超出已发送数据的 ACK。未确认窗口 64 KiB，服务保存最近 256 KiB；在线慢消费者最终阻塞 PTY 写入，不无限分配内存。输入与 `Resize` 单独有界排队，队列满时结束连接。
3. 每 20 秒 ping，10 秒超时。非正常断线保留会话 120 秒。Web 用原 ID 和已消费位置重新附着；离线时只保留最近的输出，`Ready.offset` 跳过被裁剪的字节时明确提示。偏移超前、重复附着、会话过期均拒绝。不会把旧输入自动注入新 shell。
4. `End` 表示结束或协议错误。主动正常关闭（1000）、注销、停机或重启释放当前连接，过期会话不可跨启动恢复。这里的恢复不是持久日志，也不保证按键或 shell 命令 exactly-once。
