# xx-ui

[English](README.md) · 简体中文

xx-ui 是基于 Xray 开发的 Xray 管理面板，增加了三种外部隧道出口、按路由规则自动切换主备出口的功能，以及炭黑磨砂主题。[项目仓库](https://github.com/a923946240/xx-ui)

## 在 Linux 上安装或更新

在已安装 curl 和 sudo 的服务器上执行：

```bash
(f=$(mktemp) && trap 'rm -f "$f"' EXIT && curl -fsSL --retry 3 https://raw.githubusercontent.com/a923946240/xx-ui/main/install.sh -o "$f" && sudo bash "$f")
```

脚本下载[最新稳定版](https://github.com/a923946240/xx-ui/releases/latest)并校验发行包的 SHA-256。已用 root 登录时，把 `sudo bash` 改成 `bash`。安装后运行 `x-ui` 打开管理菜单。

普通安装会在停服务或写数据库前检查现有面板。全新安装和已识别的 xx-ui 可以继续。检测到 3x-ui、面板 Docker 容器或无法识别的 x-ui 安装时，脚本会退出并提示下一步。

### 从 3x-ui 迁移

```bash
(f=$(mktemp) && trap 'rm -f "$f"' EXIT && curl -fsSL --retry 3 https://raw.githubusercontent.com/a923946240/xx-ui/main/install.sh -o "$f" && sudo bash "$f" --migrate-3x-ui check)
```

`check` 只读检查。通过后，将 `check` 改为 `backup` 可单独备份，改为 `prepare` 可备份并执行隔离导入及测试。准备阶段会生成 xx-ui 候选数据库，旧面板继续运行。正式接管原端口需要单独执行。支持范围、配置限制和切换验收见[迁移说明](docs/content/docs/en/help/migration.mdx#prepare-a-3x-ui-migration)。

## 通过外部隧道访问网站

客户端仍连接原有的 Xray 入站。在「出站」页面添加 NaiveProxy、mieru 或 TrustTunnel 出口并设置标签，再到路由规则中选择该标签。匹配规则的 TCP 连接会沿以下路径访问目标网站。

```text
客户端 → Xray 入站 → 规则指定的出站 → 本机隧道客户端 → 远端隧道服务器 → 目标网站
```

在面板所在的 Linux 主机上安装对应的隧道客户端，并准备好远端服务器的连接信息。三种外部出口均支持 TCP CONNECT。[安装步骤与支持的传输方式](docs/external-outbounds.md) · [外部出口 API](docs/content/docs/en/reference/api/external-outbounds.mdx)

## 为一条规则设置备用出口

例如，在「路由 → 路由规则」中编辑匹配 `domain:google.com` 的规则，将「出站标签」设为 A，「备用出站（自动切换）」设为 B。确认规则后，再点页面顶部的「保存」。正常时 Google 的新连接走 A，A 探测失败后新连接走 B，A 恢复并通过探测后，新连接自动切回 A。已有连接需要重连才能换出口。

默认每 15 秒通过 A 访问一次 `https://www.google.com/generate_204`。如果 Xray 模板已经设置了普通观测器或 burst 观测器，会沿用已有的探测参数。[出站与路由说明](docs/content/docs/zh/operations/outbounds-routing.mdx)

## 界面主题

暗色主题采用炭黑底色、半透明磨砂面板和背景粒子。系统开启「减少动态效果」时，面板会关闭粒子动画。

## 在 Linux 上从源码构建

在仓库根目录执行以下命令。构建需要 Go 1.27.4、Node.js 26、npm 11 或更高版本，以及供 SQLite 使用的 C 编译器。[Go 版本](go.mod) · [前端工具版本](frontend/package.json)

```sh
npm --prefix frontend ci
npm --prefix frontend run build
go build -o xx-ui .
```

生成的 `xx-ui` 可执行文件内含前端页面。要运行代理，请将 Xray 可执行文件及路由规则所需的地理数据文件放在 `bin/` 或 `XUI_BIN_FOLDER` 指定的目录下。Linux amd64 的核心文件名为 `xray-linux-amd64`。按需安装外部隧道客户端后，执行 `./xx-ui` 启动面板。[外部客户端安装脚本](scripts/install-external-clients.sh)

### 安装外部隧道客户端

进入「出站 → 外部隧道出口 → 客户端程序管理」，可以查看已安装版本、检查官方稳定版本，并安装或更新 NaiveProxy、mieru、TrustTunnel。安装在后台进行，页面显示进度和失败原因。替换程序前会校验官方安装包 SHA-256、本机 ELF 架构和版本；仅重启本面板管理的对应协议客户端，相关现有连接可能断开。旧程序会保留，供启动失败时回退。

Web 安装支持 Linux amd64、arm64；NaiveProxy 解压需要 `xz`。仅接受固定的官方 GitHub 仓库，默认沿用面板网络出站；`XUI_EXTERNAL_CLIENT_PROXY` 可以只为这些下载指定代理。当前版本来自程序自身输出，不根据文件名猜测；NaiveProxy 的发布构建后缀可在经过 Web 校验安装后识别。不提供任意可执行文件上传功能。

也可以通过命令行安装。Linux 构建包包含 `scripts/install-external-clients.sh`。如果只复制编译后的面板程序部署，也应将该脚本复制到面板安装目录下的 `scripts/` 中。

进入面板安装目录，以能够写入二进制目录的用户执行：

```sh
bash scripts/install-external-clients.sh "${XUI_BIN_FOLDER:-./bin}/external-proxies" all
```

将 `all` 换为 `naive`、`mieru` 或 `trusttunnel` 可只安装一种客户端。脚本从官方发布地址下载固定版本并校验 SHA-256。面板会在该目录中查找文件名为 `naive`、`mieru`、`trusttunnel` 的可执行文件。安装文件不会自动创建出口，也不会重启面板。

## 上游与许可证

[许可证和来源声明](NOTICE.md)

## 连接审计

在侧栏打开**流量审计**，查看本机 Xray 访问记录、来源 IP 位置、账号用量及在线 IP。采集默认关闭，提供保留上限和自动清理，位置查询使用可选的本地 MMDB 数据库。[开启方法与数据边界](docs/connection-audit.md)。
