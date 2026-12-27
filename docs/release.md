**用户名改为可选，首次进入 Web 控制台会说明重启后哪些内容会保留。**

- 「新建实例」默认使用镜像自带的账户，不再预填 `root`。如需设置实例密码，请先填写用户名。升级不改变已有实例的账户。
- 项目放到 `/workspace`，已挂载的 `/exchange` 也会保留。重启时重新加载镜像并恢复「实例设置」中的账户。临时安装的软件、改过的系统设置和终端里修改的密码不会保留。
- 点「我知道了」后，当前浏览器不再自动提示；可通过右上角 **?** 重看。终端连接和重连不会抢走弹窗的键盘焦点。
- 仍可选择 Arch Linux、Ubuntu、Ubuntu LTS、Debian 预设或输入公开 OCI 镜像地址拉取并启动。升级前请备份数据卷。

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
