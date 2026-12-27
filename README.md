<p align="center"><img width="88" alt="TinyBox" src="web/public/tinybox.svg"></p>

# TinyBox · 个人 Linux 开发盒子

用浏览器创建多个 Linux 实例，直接进入终端。每个盒子有自己的内核运行状态、内存、终端和持久工作区。服务基于 [go-linux](https://github.com/goccy/go-linux)，不需要 `/dev/kvm`、特权容器、Docker socket、SSH 或 LightOS。控制台参考了 [Catflap](https://github.com/ca-x/catflap) 的工作空间 / 实例设置分层和启动后状态核验，不注册为平台原生 LightOS 实例。

[下载 Docker、CLI、NSGo 客户端](https://github.com/ca-x/tinybox/releases/latest) · [懒猫微服 LPK](https://github.com/lazycat-contrib/tinybox-lzcapp/releases/latest) · [终端协议与恢复语义](docs/protocol.md)

![Alpine 与用户导入的 Ubuntu 并行运行，Web 终端连接 Ubuntu](docs/console.png)

## 用 Docker 启动

发布包的**宿主**为 Linux/amd64；模拟的**客机**为 Linux/ARM64。前者是运行 Docker 的机器，后者是实例里执行的程序。默认使用 Alpine 3.23.8。CPU 是软件模拟的，适合开发、教学、运行脚本，不适合高负载编译或不可信多租户。

```sh
# 在一个空目录中运行。也可直接从 Releases 页面下载这两个文件。
gh release download -R ca-x/tinybox -p compose.yaml -p tinybox-linux-amd64.tar.gz
docker load -i tinybox-linux-amd64.tar.gz

# 首次创建密钥并私密保存到当前目录。不要把 .env 提交到 Git。
(umask 077; set -C; printf 'TINYBOX_TOKEN=%s\n' "$(openssl rand -hex 32)" > .env)
docker compose up -d --no-build
```

打开 <http://127.0.0.1:8080>，用 `.env` 中的密钥登录。默认只监听宿主回环地址。也可以克隆仓库后设置 `TINYBOX_TOKEN` 并运行 `docker compose up -d --build`。服务使用 UID 65532，数据卷 `tinybox-data` 挂在 `/data`。更新时重新加载镜像并执行 `docker compose up -d --no-build --force-recreate`；**不要执行 `down -v`**，它会删除数据卷。

### 工作空间与实例设置

- **右上角设置 → 资源与默认值**：调整总内存预算、默认镜像、内存、公网访问、自动启动以及已提供的交换目录。设置保存在 Ent + [enlite](https://github.com/lib-x/enlite) SQLite 中。预算即时生效，不会强制关闭实例；其余默认值只用于之后在 Web 新建的实例。
- **新建实例**：每台 1 vCPU，256–2048 MiB。默认预算 2048 MiB，可同时分配 4 台 512 MiB，或混合大小。停止后归还分配额。预算不涵盖 Go 运行时、缓存和镜像转换开销，请给宿主留余量。自启按创建顺序执行，超预算的实例保持停止，启动错误记入服务日志。
- **实例设置**：点名称右侧滑杆按钮。停机后可重命名、更换镜像、调整内存、网络和交换目录。自启也可在线切换。默认离线；开启后允许域名解析和公网 TCP 80 / 443，不提供内网访问或入站端口映射。
- **持久化边界**：`/workspace` 是主目录和工作目录，映射到 `workspaces/<实例 ID>`。停机后进程、系统目录及临时安装的软件会重置；常用工具请预装到镜像。移除只删除配置，不删除文件，也不会把同名新实例指向旧数据。更换镜像则**沿用**当前工作区。
- **备份**：停服务后备份整个数据卷，包括 SQLite、`images` 和 `workspaces`；交换目录在卷外，需另行备份。一个数据目录仅支持一个写入服务，不要在多节点间共享实时数据库。

### 自定义 OCI 镜像

```sh
# 在自己的开发机准备镜像，无需让 TinyBox 访问宿主 Docker。
docker pull --platform linux/arm64 ubuntu:24.04
docker save -o ubuntu-24.04.tar ubuntu:24.04
# 或者：
skopeo --override-os linux --override-arch arm64 copy \
  docker://docker.io/library/debian:bookworm-slim oci-archive:debian.tar
```

在 **设置 → 镜像管理** 上传可信 `.tar`（最大 512 MiB，外层不压缩），输入名称，导入后无需重启服务。新建实例时选择，或设为全局默认。名称不可覆盖；用新名称导入更新，切换实例后再移除旧镜像。默认镜像及仍被实例引用的镜像不可删除。

- 支持 Docker save 和 OCI archive。多架构包选 `linux/arm64`；**纯 amd64 镜像不能作为客机**。普通 rootfs tar、`docker export`、磁盘镜像、ISO 均不是 OCI 归档。
- 镜像用作根文件系统，须有可执行的 `/bin/sh`，不自动运行镜像 `ENTRYPOINT`、`CMD` 或 systemd。不在宿主机执行镜像内的程序。镜像转换可能耗费较多内存和磁盘；512 MiB 是上传限制，不是展开上限。
- 不接受服务器路径、Registry 凭据或任意下载 URL。请只导入自己构建或验证过的镜像，勿将管理权限交给不信任的人。

## 远程连接

独立部署使用 HTTPS 反向代理，保留原始 Host、Origin 和 WebSocket Upgrade。代理需允许长连接，大镜像还需调整上传大小和超时。不要把密钥写在 URL 中，也不要明文暴露管理端口。访问密钥相当于该服务全部实例的管理权限。浏览器登录换取 12 小时 HttpOnly Cookie，注销撤销会话并断开关联终端。

- **NSGo**：解压 Linux x86-64 桌面包并保留目录内动态库。输入服务根地址和密钥，加载列表，选择运行中的实例连接，或直接启动并连接。远程失败不会回退为本机 shell。桌面客户端目前手动重连。
- **CLI**：容器内执行 `docker compose exec tinybox tinyboxctl ps`，或下载 `tinyboxctl-linux-amd64`，重命名为 `tinyboxctl` 并 `chmod +x`。远程只允许 HTTPS，回环测试可用 HTTP。

```sh
export TINYBOX_URL=https://box.example.org
# 从安全来源设置 TINYBOX_TOKEN；以下 dev 是从控制台创建的实例名。
tinyboxctl ps
tinyboxctl start dev
tinyboxctl exec dev /bin/sh -c 'uname -m; pwd; ls'
tinyboxctl restart dev
tinyboxctl stop dev
```

**懒猫微服**：安装 [独立 LPK](https://github.com/lazycat-contrib/tinybox-lzcapp)，通过平台启动器登录。每位用户拥有自己的服务和实例数据；可用时 `/exchange` 对应个人网盘 `TinyBox/<实例 ID>`。LPK 不另外打开外网密钥入口。独立 Docker 版和远程客户端均不依赖懒猫。

### 部署侧配置

日常设置从控制台修改。以下属于部署边界，不允许网页指定任意宿主目录、监听端口或读取服务器密钥：

| 变量 | 用途 |
| --- | --- |
| `TINYBOX_TOKEN` | 独立服务访问密钥，至少 16 个字符，推荐随机 32 字节。换密钥后重建容器。 |
| `TINYBOX_ADDR` | 原生服务默认 `127.0.0.1:8080`，容器内 `:8080`。 |
| `TINYBOX_DATA` / `TINYBOX_GUEST` | 数据根及内置镜像源目录，原生默认 `data` / `guest`。 |
| `TINYBOX_BUDGET_MIB` | **仅首次初始化**的预算，默认 2048，之后以界面保存的值为准。 |
| `TINYBOX_EXCHANGE` | 可选，宿主提供的专用交换根，需挂入容器且 UID 65532 可写。用户可按实例关闭挂载。 |
| `TINYBOX_GATEWAY_KEY` | 仅供可信 LPK 网关；不要在公网反代中透传同名认证头。 |

## 开发与验证

Linux，Go 1.27.5，Node.js 24+，npm，Buf CLI，GNU Make，curl。新 checkout 先 `make build` 生成 Web 静态资源并按 SHA-256 准备 Alpine；再设密钥运行 `bin/tinybox`。开发 Web 可用 `cd web && npm run dev`，默认代理到本机 8080。

```sh
make test                    # Buf lint、真实客机与 PTY 集成测试、NSGo 无窗口测试
go test -race ./internal/{api,vm,pty,client}
make desktop                 # dist/TinyBox-desktop-linux-amd64.tar.gz
make docker                  # Dockerfile，多阶段构建并测试
make docker-local            # Linux 宿主已有工具链时复用相同 scratch 阶段
```

Ent schema 在 `internal/store/ent/schema`，协议在 `proto/tinybox/v1`。生成物已入库。改动后在 `web` 已 `npm ci` 的前提下运行 `make generate`。需要 Ent CLI v0.14.6（Go 1.27 可在独立工具模块同时 `go get entgo.io/ent/cmd/ent@v0.14.6 golang.org/x/tools@v0.54.0` 再 `go install entgo.io/ent/cmd/ent`）、`protoc-gen-go` v1.36.11、Buf CLI v1.76，ES 插件由 npm 锁定。

`gh workflow run build.yml --ref main` 构建并测试。发布维护者更新 `desktop/nsgo.yaml` 版本与 `docs/release.md` 后加 `-f publish=true`，通过全部验证才会由 `gh release create` 为该提交发布。发行包包含 Linux 内核，请保留[许可、归属和对应源码](THIRD-PARTY.md)。
