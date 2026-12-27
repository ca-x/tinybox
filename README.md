<p align="center"><img width="88" alt="TinyBox" src="web/public/tinybox.svg"></p>

# TinyBox · 个人 Linux 开发盒子

用浏览器创建多个 Linux 实例，直接进入终端。每个盒子有自己的内核运行状态、内存、终端和持久工作区。服务基于 [go-linux](https://github.com/goccy/go-linux)，不需要 `/dev/kvm`、特权容器、Docker socket、SSH 或 LightOS。控制台参考了 [Catflap](https://github.com/ca-x/catflap) 的工作空间 / 实例设置分层和启动后状态核验，不注册为平台原生 LightOS 实例。

[下载 Docker、CLI、NSGo 客户端](https://github.com/ca-x/tinybox/releases/latest) · [懒猫微服 LPK](https://github.com/lazycat-contrib/tinybox-lzcapp/releases/latest) · [终端协议与恢复语义](docs/protocol.md)

![六台实例并行运行，Web 终端以 coder 连接 Debian](docs/console.png)

## 用 Docker 启动

发布包的**宿主**为 Linux/amd64；模拟的**客机**支持 Linux/ARM64 和 Linux/AMD64（x86-64）。前者是运行 Docker 的机器，后者是实例里执行的程序。内置两种架构的 Alpine 3.23.8，默认 ARM64。AMD64 支持仍处于实验阶段。CPU 是软件模拟的，适合开发、教学、运行脚本，不适合高负载编译或不可信多租户。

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

首次进入 Web 控制台时，会弹出[重启说明](docs/restart.png)。点「我知道了」后，同一浏览器在该站点不再自动提示；右上角的 **?** 可以随时重看。仅关闭或按 Esc 不会记为确认。浏览器只在本地记录确认标记，不保存访问密钥或实例密码。

- **右上角设置 → 资源与默认值**：调整总内存预算、默认镜像、内存、公网访问、自动启动以及已提供的交换目录。设置保存在 Ent + [enlite](https://github.com/lib-x/enlite) SQLite 中。预算即时生效，不会强制关闭实例；其余默认值只用于之后在 Web 新建的实例。
- **新建实例**：每台 1 vCPU，256–2048 MiB。默认预算 2048 MiB，可同时分配 4 台 512 MiB，或混合大小。停止后归还分配额。预算不涵盖 Go 运行时、缓存和镜像转换开销，请给宿主留余量。自启按创建顺序执行，超预算的实例保持停止，启动错误记入服务日志。
- **实例设置**：点名称右侧滑杆按钮。停机后可重命名、更换镜像、设置实例账户、调整内存、网络和交换目录。自启也可在线切换。默认离线；开启后允许域名解析和公网 TCP 80 / 443，不提供内网访问或入站端口映射。
- **持久化边界**：`/workspace` 是主目录和工作目录，映射到 `workspaces/<实例 ID>`。停机后进程、系统目录及临时安装的软件会重置；常用工具请预装到镜像。移除只删除配置，不删除文件，也不会把同名新实例指向旧数据。更换镜像则**沿用**当前工作区。
- **备份**：停服务后备份整个数据卷，包括 SQLite、`images` 和 `workspaces`；交换目录在卷外，需另行备份。一个数据目录仅支持一个写入服务，不要在多节点间共享实时数据库。

### 自定义 OCI 镜像

**不需要先打包或上传。** 打开「新建实例 → 在线拉取」，点预设或输入公开镜像地址，例如 `ubuntu:24.04`、`docker.io/library/debian:stable-slim`、`ghcr.io/owner/image:tag` 或 `仓库/镜像@sha256:…`。预设只填入地址，标签、架构和自动建议的本地名称都可以改。点「拉取并启动」，看到终端后即可使用。完全离线时选「本地镜像 → Alpine」。

| 预设 | 官方镜像标签 | 说明 |
| --- | --- | --- |
| Arch Linux | `archlinux:latest` | 滚动发行版，官方镜像仅 AMD64 |
| Ubuntu | `ubuntu:rolling` | 最新稳定版，包括非 LTS |
| Ubuntu LTS | `ubuntu:latest` | 最新长期支持版 |
| Debian | `debian:stable` | 最新稳定版 |

![从 Debian 预设创建实例，可修改用户名、密码、镜像地址及架构](docs/presets.png)

- **选择架构**：自动模式优先 `linux/arm64`，没有时选 `linux/amd64`。只想用 x86-64 时选 AMD64，若该标签不提供对应版本会明确报错。
- **网络**：拉取由服务端执行，和实例的联网开关无关。仅支持允许匿名读取的公网 HTTPS 443 仓库，不接受凭据、内网、任意文件 URL 或服务器路径。若 Docker Hub 直连失败，在「设置 → 资源与默认值 → Docker Hub 镜像源」填写可信域名或域名/前缀，例如 `public.ecr.aws/docker`，留空恢复直连。该设置仅影响后续 Docker Hub 拉取，镜像源可能不同步或不含所需标签。
- **保存与更新**：「设置 → 镜像管理」可单独拉取、查看来源、架构与清单摘要，或移除未使用镜像。下载时有进度，可取消。标签仅在拉取时解析，重启复用本地归档，不自动更新。更新请换新名称，停机切换后再删除旧镜像。默认镜像及被引用的镜像无法删除。网络中断后先刷新列表确认结果。
- **镜像要求**：只用可信、有可执行 `/bin/sh` 的 Linux 基础镜像。TinyBox 把镜像作为根文件系统，不启动镜像的 `ENTRYPOINT`、`CMD` 或 systemd。512 MiB 是归档上限，**不是解压上限**；转换还会占用内存与磁盘。
- **可选离线导入**：「设置 → 镜像管理 → 本地上传」支持 `docker save` 或 OCI archive 导出的 `.tar`（外层不压缩），不支持 `docker export`、普通 rootfs、ISO 或磁盘镜像。例如：

```sh
docker pull --platform linux/amd64 ubuntu:24.04
docker save -o ubuntu-24.04.tar ubuntu:24.04
```

### 实例用户名和密码

- **用户名和密码都是可选项**。新建时默认留空，沿用镜像的 `USER`（未指定时通常是 `root`）。也可以显式输入 `root` 或 `coder` 等普通用户名。用户名最多 32 位，以小写字母或 `_` 开头，其余可含数字和 `-`。升级不改变已有实例的账户。Web 终端、NSGo 和 CLI 命令都以所选身份运行。
- 在「实例设置」中保存的账户配置会在每次启动时恢复；在终端用 `passwd` 改的密码、手工创建的用户等系统层修改只对本次运行有效。
- 密码可选，只用于实例里的 Linux 账户。**不是**控制台密钥、仓库凭据或 SSH 登录方式。设置密码时需指定用户；不要复用其他账户的密码。服务只保存加盐哈希，每次启动在客机内恢复账户。停机编辑时密码留空表示保留，也可替换或勾选清除，恢复镜像默认值。更换镜像或用户名不沿用旧密码。
- 普通用户使用 UID 1000 以便读写 `/workspace`。镜像需提供 `useradd` 或 BusyBox `adduser`；已有 UID 1000 且用户名不同（如 Ubuntu）时会用 `usermod` 在临时系统层改名。TinyBox 不安装 `sudo`，不替换系统账号。设置密码还需要 `chpasswd -e`。极简镜像若缺少工具，可用 `root` 并留空密码。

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
npm --prefix web run test:browser  # 本机测试服务需 TINYBOX_TOKEN 和 Chrome；可用 TINYBOX_URL 和 CHROME_BIN 指定地址和浏览器
go test -race ./internal/{api,vm,pty,client}
make desktop                 # dist/TinyBox-desktop-linux-amd64.tar.gz
make docker                  # Dockerfile，多阶段构建并测试
make docker-local            # Linux 宿主已有工具链时复用相同 scratch 阶段
```

Ent schema 在 `internal/store/ent/schema`，协议在 `proto/tinybox/v1`。生成物已入库。改动后在 `web` 已 `npm ci` 的前提下运行 `make generate`。需要 Ent CLI v0.14.6（Go 1.27 可在独立工具模块同时 `go get entgo.io/ent/cmd/ent@v0.14.6 golang.org/x/tools@v0.54.0` 再 `go install entgo.io/ent/cmd/ent`）、`protoc-gen-go` v1.36.11、Buf CLI v1.76，ES 插件由 npm 锁定。

`gh workflow run build.yml --ref main` 构建并测试。发布维护者更新 `desktop/nsgo.yaml` 版本与 `docs/release.md` 后加 `-f publish=true`，通过全部验证才会由 `gh release create` 为该提交发布。发行包包含 Linux 内核，请保留[许可、归属和对应源码](THIRD-PARTY.md)。
