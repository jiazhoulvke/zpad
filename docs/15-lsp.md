# 15 — LSP、工作区搜索与导航历史

本文记录 ZPad 的语言服务器支持、工作区搜索与 VS Code 风格的导航返回。

## LSP

ZPad 通过 `github.com/sourcegraph/jsonrpc2` 与语言服务器通信，使用 LSP 3.17 的
stdio 传输（Content-Length 帧）。编辑器侧使用 MyGo v0.10.0 `ui/editor` 内置的
`OnCompletion` / `OnHover` / `OnDefinition` / `SetDiagnostics` 接口。

### 配置

LSP **默认关闭**。在「设置 → 语言服务器」中：

- 打开「启用语言服务器」总开关；
- 为需要的语言填写启动命令，例如 Go 填 `gopls`；
- 命令按 `exec.Command(name, args...)` 启动，不经过 shell；可执行文件从 `PATH` 查找。

服务器按语言 id 管理，当前支持 Go（`gopls`），架构上也识别 TypeScript、JavaScript、
Python、Rust 的语言名。未配置命令的语言不启动服务器。

### 功能

- **补全**：输入时自动请求（约 120 ms debounce），显式 `Ctrl+Space` 立即请求。
  过期请求通过 context 取消并用代际号丢弃，不会把旧结果画到别的标签。
- **悬浮文档**：指针悬停约 100 ms 后请求，显示 Markdown 文档文本。
- **诊断**：`publishDiagnostics` 缓存并按版本推送给所有显示该文件的标签，
  MyGo 会把旧版本的诊断随编辑位移。
- **跳转定义**：`F12` 或 Cmd/Ctrl+click，跳到第一个定义位置；目标文件未打开时自动打开。
- **引用 / 调用者 / 实现**：编辑器右键菜单「查找引用 / 查看调用者 / 查看实现」，
  或 `Shift+F12` 打开引用浮层；结果可点击跳转。

### 限制

- 只实现补全、悬浮、诊断、定义跳转与引用列表；不做格式化、重命名、代码动作、
  语义高亮、inlay hints。
- 诊断若无法确认版本则整批丢弃，不会把错位的结果显示出来。
- `jsonrpc2` 的 `VSCodeObjectCodec` 忽略 `Content-Type` 头；本机 `gopls` 验证通过。
- 文件重命名 / 另存为时会发送 `didClose(old)` + `didOpen(new)`，保持服务端 URI 同步。
- 只读、超 20 MB / 50 万行、未命名或未识别语言的文件不启用 LSP。

## 工作区搜索

`Ctrl+Shift+F` 在打开工作区时搜索整个工作区；无工作区时仍只搜索已打开的文件。

- 已打开的文件使用其 Buffer 快照，包含未保存内容；工作区扫描不会重复读它们。
- 未打开的工作区文件按 `internal/encoding` 解码后扫描；二进制文件或超过 20 MB 的文件跳过。
- 跳过 `.git`、`node_modules` 和隐藏文件；解析工作区的 `.gitignore`（简化版：
  支持 `/`、`!`、`*`、`?`、`**`，不处理字符类、转义、全局 ignore 与符号链接）。
- 扫描在后台进行，可被新查询取消；最多 10,000 个文件、每文件 200 条、总计 2,000 条结果。
- 结果按文件分组，点击或回车打开文件并定位到对应行。

## 导航返回

- `Alt+Left`：返回上一个跳转前的位置；`Alt+Right`：前进。
- 跳转定义与引用列表跳转前会记录当前光标位置；请求失败或空结果不记录。
- 目标文件已关闭时自动跳过；历史不跨会话保存。
- 这两个键与编辑器的「按词 / 子词移动」冲突，作为窗口级动作覆盖（同 VS Code）。
