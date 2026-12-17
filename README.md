# 烟神殿SSH

一款面向 Windows 64 位系统的中文 SSH 和 SFTP 桌面客户端。使用 Go、Wails、React、TypeScript 和 xterm.js 构建。

## 功能

- 管理会话分组和收藏，按关键词搜索，双击连接，最多同时显示四个终端。
- 使用密码或私钥登录，核对主机指纹，网络中断后可自动重连。
- 通过 SFTP 拖拽传输文件和文件夹、校验断点并续传、查找文件、编辑远程文本、收藏目录。
- 收藏单行命令，点击填入终端后按回车执行。监控面板可查看 Linux 的 CPU、内存和磁盘使用情况。

## 使用

双击 `烟神殿SSH.exe`。首次启动时设置管理员密码，之后用此密码解锁。程序依赖 Microsoft Edge WebView2 运行时。管理员密码无法找回，请妥善保管。

成功连接后默认加密保存 SSH 凭据，可在连接时取消勾选。“安全设置”支持导出选中的 SSH 用户名和密码到加密的 KeePass 数据库，私钥和管理员密码不会导出。

更多操作见 [使用说明](docs/使用说明.txt)。

## 从源码构建

在 Windows x64 上安装 Go 1.26.2 及以上版本、Node.js 22.18 及以上版本和 npm。在项目根目录的 PowerShell 中运行以下命令。

```powershell
.\build-release.ps1
```

脚本按锁文件安装前端依赖，生成前端与 Windows 资源，运行 Go 测试，并输出 `output/烟神殿SSH.exe` 和 `烟神殿SSH-Windows-x64.zip`。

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
