**直接在 Web 拉取 OCI 镜像，支持 ARM64 和 AMD64 客机。** 可同时运行多个 Linux 开发盒子，内置终端，也可用 NSGo 或 CLI 连接独立服务，无需懒猫、SSH 或 KVM。

- 「新建实例 → 在线拉取」选择 Arch Linux、Ubuntu 最新稳定版、Ubuntu LTS、Debian stable，或填写公开镜像地址，点击「拉取并启动」。支持自动或手动指定架构。归档限 512 MiB，镜像需包含 `/bin/sh`。
- 「设置 → 资源与默认值」可指定 Docker Hub 镜像源；「镜像管理」可查看来源、架构与摘要，仍支持离线导入。仅支持公网 HTTPS 匿名拉取，标签不会在重启时自动更新。
- 可设实例 Linux 用户和可选密码，停机后可修改或清除。只保存加盐哈希。实例密码不替代服务访问密钥。升级前请备份数据卷；旧实例继续使用原镜像账户和工作区。

### 下载

- `tinybox-linux-amd64.tar.gz`：Docker 镜像，搭配 `compose.yaml`。宿主 Linux/amd64；内置两种架构的 Alpine 3.23.8，AMD64 客机支持为实验性功能。
- `TinyBox-desktop-linux-amd64.tar.gz`：NSGo 图形客户端，解压后保留同目录的库文件。
- `tinyboxctl-linux-amd64`：CLI，下载后 `chmod +x tinyboxctl-linux-amd64`。
- `tinybox-sources.tar.gz`：匹配本次构建的服务端、内核与相关第三方源码及构建配方；`SHA256SUMS`：校验和。

```sh
# 下载镜像与 compose.yaml 后，在同一目录运行；首次设置的密钥请保存好。
docker load -i tinybox-linux-amd64.tar.gz
export TINYBOX_TOKEN="$(openssl rand -hex 32)"
docker compose up -d --no-build
```

用 `$TINYBOX_TOKEN` 登录 http://127.0.0.1:8080 。项目保存到 `/workspace`；关机或重启时系统层重置。仅导入可信镜像，远程访问需 HTTPS。

[使用文档](https://github.com/ca-x/tinybox#readme) · [懒猫微服独立 LPK](https://github.com/lazycat-contrib/tinybox-lzcapp/releases)
