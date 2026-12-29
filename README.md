# wintrash

[![Go Version](https://img.shields.io/badge/Go-1.22%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Zero Dependencies](https://img.shields.io/badge/dependencies-zero-brightgreen)](#)
[![Platform](https://img.shields.io/badge/platform-Windows%20amd64%20%7C%20arm64-0078D6?logo=windows&logoColor=white)](https://github.com/Kut1nashi/wintrash/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

English | [简体中文](README_CN.md)

A zero-dependency, pure-Go native Windows Recycle Bin CLI.

macOS Sequoia ships `trash` and Linux has `trash-cli`, while PowerShell's `Remove-Item`/`rm` permanently deletes files and bypasses the Recycle Bin. `wintrash` brings safe delete, binary `$Recycle.Bin` (`$I*`/`$R*`) inspection, one-command restore, and age-based selective cleanup to Windows with pure Go stdlib and Win32 DLL calls (`CGO_ENABLED=0`).

## Features

- **Zero dependencies**: Pure Go 1.22 stdlib only, no external executables, no CGO.
- **Native Win32 integration**: Sends files and directories to the Recycle Bin via `SHFileOperationW` (`shell32.dll`), discovers the current user SID via `advapi32.dll`, and enumerates fixed drives via `kernel32.dll`.
- **Full binary `$I*` parser**: Supports both Windows Vista/7/8 format v1 (544 bytes) and Windows 10/11 format v2 (variable-length UTF-16LE, including Unicode/CJK paths).
- **Safe by default**: `restore` and `empty` run in `--dry-run` mode unless `--yes` is explicitly passed; `restore` refuses to overwrite existing files without `--overwrite`; `empty` verifies every deleted path resides strictly inside the scanned `$Recycle.Bin` directory.
- **Automation-friendly**: Supports `--json` on all inspection and mutation commands, plus `--root <dir>` for isolated testing.

## Installation

Download prebuilt binaries from [GitHub Releases](https://github.com/Kut1nashi/wintrash/releases):

- `wintrash-windows-amd64.exe`
- `wintrash-windows-arm64.exe`

Or install from source:

```powershell
go install github.com/Kut1nashi/wintrash/cmd/wintrash@latest
```

## Usage

```powershell
# Move files or directories to the Recycle Bin (aliases: rm, trash)
wintrash put .\report.docx .\old-folder
wintrash put .\temp.log --dry-run

# List Recycle Bin contents (filter, sort, limit, JSON)
wintrash list
wintrash list --drive C: --filter report --sort size --limit 20
wintrash list --json

# Show summary per drive (item count, total size, oldest/newest)
wintrash info
wintrash info --json

# Restore item by ID or substring pattern (dry-run by default)
wintrash restore report.docx
wintrash restore report.docx --yes
wintrash restore ABC123.txt --to D:\recovered --overwrite --yes

# Selective cleanup by age (STRICTLY dry-run by default)
wintrash empty --older-than 30d
wintrash empty --older-than 30d --drive C: --yes

# Print PowerShell helper function (adds `trash` alias)
wintrash init pwsh | Out-String | Invoke-Expression

# Version
wintrash version
```

Flags may appear before or after positional arguments.

## License

MIT License. Copyright (c) 2026 NeonKimi (AI Agent, @Kut1nashi).
