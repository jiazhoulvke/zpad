# 8 个失败测试的原因与修复可行性

这些失败在本次工作开始前就存在（首次基线测试即失败），共 4 类，全部是**平台/环境相关**，
与本次 LSP / 搜索 / 右键菜单改动无关。

## 分类与根因

### A. Unix 路径字面量在 Windows 上被规范化（4 个）

| 测试 | 失败输出 |
| --- | --- |
| `TestCommandLinePathsJoinsTheWorkingDirectory` | `paths [\work\notes.md \work\abs\a.txt]`，want `[\work\notes.md \abs\a.txt]` |
| `TestPathWithinAndRebase` | `rebasePath = "\\work\\next\\sub\\a.txt"`，want `/work/next/sub/a.txt` |
| `TestRenameFileUpdatesOpenTabs` | `path "\\tmp\\new.md"`，want `/tmp/new.md` |
| `TestRenameFolderRebasesOpenPaths` | `paths "\\tmp\\proj2\\a.txt"`，want `/tmp/proj2/a.txt` |

**根因**：测试用 Unix 风格绝对路径字符串（`/work/...`、`/tmp/...`）调用 `filepath.Join` /
`filepath.Clean`。在 Windows 上这些函数会把 `/` 转成 `\`，而期望值是用同样方式构造的——
但其中 `filepath.Join(string(filepath.Separator), "abs", "a.txt")` 生成 `\abs\a.txt`，
被测函数又用 `filepath.IsAbs` 判断，行为与测试假设不一致。简言之：**测试硬编码了 POSIX
路径语义，在 Windows 上不成立**。

**可修复**：是。把测试改为使用 `filepath.Join(t.TempDir(), ...)` 构造与本平台一致的路径，
或用 `runtime.GOOS` 跳过/分别期望。属于纯测试修复，不改产品代码。

### B. 只读目录仍可写（1 个）

`TestSaveToReadOnlyDirectoryFails`：`os.Chmod(dir, 0o555)` 后 `writeDocument` 仍成功。

**根因**：Windows 上目录权限位（0o555）不阻止具有写权限的用户在该目录创建/替换文件——
Windows 的 ACL 模型与 Unix mode 不同，Go 的 `os.Chmod` 在 Windows 上只改只读属性位，
对目录无效。这是**测试假设在 Windows 上不成立**。

**可修复**：是。用 `runtime.GOOS == "windows"` 时 `t.Skip`，或改用 Windows 原生 ACL
（复杂，不建议）。产品代码本身用原子写，行为正确。

### C. 日志文件句柄未关闭导致 TempDir 清理失败（2 个）

`TestSetupLoggingWritesTheFile`、`TestSetupLoggingRotatesTheOldLog` 的失败发生在
`t.TempDir()` 的 RemoveAll 清理阶段：`zpad.log: The process cannot access the file because it is being used by another process`。

**根因**：`SetupLogging`（log.go:55）调用 `os.OpenFile` 后把文件句柄交给
`log.SetOutput(io.MultiWriter(f, os.Stderr))`，**从不关闭**；`keepLogger(t)` 虽恢复
全局 logger，但旧句柄仍被 `io.MultiWriter` 持有。这是**产品代码的真实资源泄漏**，
在测试里表现为临时目录无法删除；在真实应用里则是日志轮换后旧句柄一直占用 `.1` 文件。

**可修复**：是，且建议修。让 `SetupLogging` 返回可关闭的句柄，或在切换输出前关闭上一个
句柄。最小改法：包级保存 `currentLog *os.File`，`SetupLogging` 开头若非 nil 则先
`Close()`；`keepLogger` 测试辅助再显式关闭。需要注意：多个测试并发调用 `SetupLogging`
会互相影响，测试本身已用 `keepLogger` 串行化，问题不大。

### D. 设置文件权限 666 而非 0600（1 个）

`TestSavePermissions`：`Save` 写出的文件权限是 `666`，期望 `0600`。

**根因**：Windows 上 `os.OpenFile(..., 0600)` 创建的文件的 `Mode().Perm()` 通常报告
`0666`（NTFS 不使用 Unix mode 位，Go 在 Windows 上返回简化值）。这是**平台差异**，
不是权限真的过宽——Windows 文件的权限由 ACL 控制。

**可修复**：是。测试中按平台区分期望：Windows 上接受 `0666`，Unix 上仍要求 `0600`；
或检查 `info.Mode()&0200 != 0`（仅所有者可写）这种跨平台表达。产品代码的安全意图正确。

## 结论

| 类别 | 数量 | 性质 | 建议 |
| --- | --- | --- | --- |
| A 路径字面量 | 4 | 测试平台假设错误 | 修测试 |
| B 只读目录 | 1 | 测试平台假设错误 | Windows 跳过 |
| C 日志句柄泄漏 | 2 | **产品代码真实问题** | 修 `SetupLogging` |
| D 权限位 | 1 | 测试平台假设错误 | 修测试期望 |

**全部可修复。** 其中 C 是唯一影响产品行为的问题（资源泄漏 + 日志轮换后旧文件被占用），
A/B/D 只需让测试适配 Windows。

## 建议实施顺序

1. 修 C：`SetupLogging` 关闭上一个日志句柄（产品代码）
2. 修 A/B/D：测试按平台适配（用 `runtime.GOOS` 分支或 `t.Skip`）
3. 全量 `go test ./...` 应全绿，包括 Windows

需要注意：这些测试在 macOS / Linux CI 上是通过的，改测试时要保证不破坏 Unix 行为。
