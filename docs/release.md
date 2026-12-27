轻量的个人 Linux 开发盒子。Web 控制台同时管理多个实例，内置交互终端、持久工作区、工作空间设置与 OCI 镜像导入。可直接用 NSGo 客户端或 CLI 访问独立部署，无需懒猫、SSH 或 KVM。

- `tinybox-linux-amd64.tar.gz`：Docker 镜像，搭配 `compose.yaml`。**宿主 Linux/amd64，客机 Linux/ARM64**。内置 Alpine 3.23.8，支持含 `linux/arm64` 的 OCI / Docker `.tar` 归档，需要 `/bin/sh`。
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
