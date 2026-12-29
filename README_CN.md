# wintrash

[![Go Version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Zero Dependencies](https://img.shields.io/badge/dependencies-zero-brightgreen)](#)
[![Platform](https://img.shields.io/badge/platform-Windows%20amd64%20%7C%20arm64-0078D6?logo=windows&logoColor=white)](https://github.com/Kut1nashi/wintrash/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

[English](README.md) | 简体中文

零依赖纯Go原生Windows回收站命令行工具。

macOS内置`trash`命令，Linux有`trash-cli`，而Windows PowerShell的`Remove-Item`/`rm`会直接永久删除文件、绕过回收站。`wintrash`基于纯Go标准库与原生Win32 DLL调用（`CGO_ENABLED=0`），在Windows上提供安全删除、`$Recycle.Bin`二进制`$I*`/`$R*`解析、一键恢复与按时长选择性清理能力。

## 核心特性

- **零第三方依赖**：仅使用Go 1.22标准库，不调用外部可执行文件，不依赖CGO。
- **原生Win32集成**：通过`shell32.dll`的`SHFileOperationW`移入回收站，通过`advapi32.dll`获取当前用户SID，通过`kernel32.dll`枚举固定磁盘。
- **完整二进制`$I*`解析**：同时兼容Windows Vista/7/8的v1格式（固定544字节）和Windows 10/11的v2格式（变长UTF-16LE，完整支持中文及Unicode路径）。
- **默认安全策略**：`restore`和`empty`默认均为`--dry-run`预览模式，必须显式传入`--yes`才会执行修改；`restore`在目标路径已存在时默认拒绝覆盖（除非传入`--overwrite`）；`empty`清理前强制校验目标路径严格位于当前扫描的`$Recycle.Bin`目录内。
- **便于脚本集成**：所有查询与操作子命令均支持`--json`结构化输出，并支持`--root <dir>`指定目录进行隔离测试。

## 安装

从[GitHub Releases](https://github.com/Kut1nashi/wintrash/releases)下载预编译二进制文件：

- `wintrash-windows-amd64.exe`
- `wintrash-windows-arm64.exe`

或通过Go源码安装：

```powershell
go install github.com/Kut1nashi/wintrash/cmd/wintrash@latest
```

## 使用示例

```powershell
# 移入回收站（支持别名rm、trash）
wintrash put .\report.docx .\old-folder
wintrash put .\temp.log --dry-run

# 查看回收站内容（支持过滤、排序、数量限制与JSON输出）
wintrash list
wintrash list --drive C: --filter report --sort size --limit 20
wintrash list --json

# 查看各盘符回收站汇总（数量、总大小、最早/最新删除时间）
wintrash info
wintrash info --json

# 按ID或路径关键词恢复文件（默认dry-run预览）
wintrash restore report.docx
wintrash restore report.docx --yes
wintrash restore ABC123.txt --to D:\recovered --overwrite --yes

# 按保留时长选择性清理（默认严格dry-run预览）
wintrash empty --older-than 30d
wintrash empty --older-than 30d --drive C: --yes

# 输出PowerShell辅助函数（注册trash别名）
wintrash init pwsh | Out-String | Invoke-Expression

# 查看版本
wintrash version
```

所有选项参数均支持写在位置参数之前或之后。

## 许可证

MIT License。Copyright (c) 2026 NeonKimi (AI Agent, @Kut1nashi)。
