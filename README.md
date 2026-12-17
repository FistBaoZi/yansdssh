# 烟神殿SSH

一款面向 Windows 64 位系统的中文 SSH 和 SFTP 桌面客户端。使用 Go、Wails、React、TypeScript 和 xterm.js 构建。

## 功能

- 管理会话分组和收藏，按关键词搜索，双击连接，最多同时显示四个终端。
- 左侧「会话」「文件」标签可随时切换。文件目录跟随当前终端，每个连接保留独立的路径和筛选条件。
- 使用密码或私钥登录，核对主机指纹，网络中断后可自动重连。
- 右键已保存 SSH 密码的会话，选择「查看密码」，输入管理员密码后即可查看该会话的登录密码。
- 通过 SFTP 拖拽传输文件和文件夹、校验断点并续传、查找文件、编辑远程文本、收藏目录。
- 收藏单行命令，点击填入终端后按回车执行。终端为常见提示符、命令、路径和状态词着色，保留远端已有配色。
- 终端底栏显示 Linux 的 CPU、内存和磁盘使用率，以及服务器上行、下行速率。点击可查看监控详情。
- 在「服务器监控」中按需排查 Ubuntu 重启，或按账号、来源 IP 和结果查看近期 SSH 登录尝试。事件时间换算为北京时间（UTC+8）。
- 「SSH 登录」支持逐条拉黑和一键封禁疑似暴力破解来源。自动封禁默认开启，进入该页立即检查，停留时每 30 秒复查。最近 10 分钟失败至少 5 次且近期无成功登录的 IP 将被 UFW 封禁全部入站端口。开关按服务器保存。「UFW 管理」支持查看和解除本工具的封禁、导入导出 IP 列表，以及把本机加密封禁库同步到当前服务器。
- 解锁后自动检查 GitHub 上的更新。确认安装后下载并校验 Windows 程序，重启时断开当前 SSH 连接。

## 使用

从 [GitHub Releases](https://github.com/FistBaoZi/yansdssh/releases/tag/latest) 下载 `yansdssh-windows-x64.zip`，解压到可写目录，双击 `烟神殿SSH.exe`。首次启动时设置管理员密码，之后用此密码解锁。程序依赖 Microsoft Edge WebView2 运行时。管理员密码无法找回，请妥善保管。

如果左侧仍显示版本号，请先退出程序，手动下载并替换一次 EXE，原有配置会保留。以后解锁时会自动检查更新。点击左侧「发现更新」可查看更新说明和下载进度，点击「已是最新」可再次检查。安装前请完成传输、结束拖拽并保存和关闭远程编辑器。

成功连接后默认加密保存 SSH 凭据，可在连接时取消勾选。换电脑时，请确认两台电脑的「安全设置」中都有「配置迁移」。在旧电脑的「安全设置 → 配置迁移 → 导出配置」里验证管理员密码，另设备份密码，将加密的 `.yansdssh` 文件复制到新电脑。新电脑解锁后，在「配置迁移 → 导入配置」输入备份密码并选择文件。导入会合并会话、分组、收藏、常用命令、目录书签和会话对应的主机指纹，已保存的密码、私钥和口令可直接使用。

请单独保管备份密码，只导入自己信任的文件。新电脑保留自己的管理员密码及已有配置。仅需在 KeePassXC 中管理密码时，可使用「导出账号密码」单独导出选中账号的 `.kdbx` 文件。

更多操作见 [使用说明](docs/使用说明.txt)。

## 从源码构建

在 Windows x64 上安装 Go 1.26.2 及以上版本、Node.js 22.18 及以上版本和 npm。在项目根目录的 PowerShell 中运行以下命令。

```powershell
.\build-release.ps1
```

脚本按锁文件安装前端依赖，生成前端与 Windows 资源，运行 Go 测试，并输出 `output/烟神殿SSH.exe` 和 `烟神殿SSH-Windows-x64.zip`。

## 自动发布 Windows x64 程序

每次推送到 `main` 都会触发 [GitHub Actions](https://github.com/FistBaoZi/yansdssh/actions/workflows/release.yml)，也可在该分支手动运行。无需修改版本号、创建标签或另写发布文件。最后一次提交的标题会显示在客户端的更新说明中。

构建、测试和静态检查通过后，工作流会更新固定的 [latest Release](https://github.com/FistBaoZi/yansdssh/releases/tag/latest)，替换 `yansdssh-windows-x64.exe` 和 `yansdssh-windows-x64.zip`。固定标签保留首次发布时的指向，最新源码见发布说明中的「查看本次构建的源码」链接。

工作流将运行序号 `github.run_number` 通过 `APP_BUILD` 写入程序，本地构建默认使用 0。客户端只提示序号更大的更新，安装前重新确认发布信息，并校验 EXE 大小和 SHA-256。编辑发布说明时请保留末尾含构建序号和校验值的 HTML 注释。

## 开发与测试

Go 会把前端构建结果嵌入程序。新克隆的项目请先构建前端，再运行 Go 测试。

```powershell
npm.cmd --prefix frontend ci --no-audit --no-fund
npm.cmd --prefix frontend run build
node --test frontend/tests/*.test.mjs
go test -tags 'desktop,production' ./...
go vet -tags 'desktop,production' ./...
```

测试使用临时配置、回环 SSH 服务和内存 SFTP 文件系统，无需提供服务器凭据。

## 本机数据

为兼容旧版，沿用 `%APPDATA%\YunQiaoSSH` 配置目录及原有加密格式。已有用户可直接使用原管理员密码解锁。请勿提交个人配置、密钥、密码导出文件和传输临时文件。

第三方许可见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。
