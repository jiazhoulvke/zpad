# LSP、导航历史与工作区搜索 — 实现计划 v5（四次审查修订，尚未开发）

本文件汇总调研、用户决策与四轮审查（`15-lsp-and-search-review.md` 至
`15-lsp-and-search-review4.md`）的结论。目标：在 ZPad 加入 LSP 能力、VS Code 风格的导航返回，
并把 `Ctrl+Shift+F` 从「已打开文件」扩展到「整个工作区」。v5 结合依赖库实际代码修正了
4 个协议层实现细节（N17–N20）与 1 个简化点（N21）。

## 调研结论（已核实）

### MyGo v0.10.0（项目锁定版本）
- `ui/editor` 已内置 LSP **消费端** API，无需第三方 UI 组件：
  - `State.OnCompletion func(CompletionRequest)` → `ShowCompletions(start, items)`（state.go:106）
  - `State.OnHover func(HoverRequest)` → `ShowHover(start, end, text, build)`（state.go:109）
  - `State.OnDefinition func(offset int)`：F12 / Cmd+click（state.go:119）
  - `SetDiagnostics(version, ds)`：按 Buffer 版本自动位移旧诊断（state.go:453）
  - `SetInlays`、`SetSuggestion`、`Completion`（含 `Snippet`）、`Diagnostic`、`Severity`
  - 接线范式见 `docs/ui/code-editor.md:379` 与 `examples/code-editor/main.go`。
- MyGo **不含** LSP 客户端本身；**没有** references/callers/implementations 列表控件。
- `ui.Element.HandleInput` 只在该元素持有键盘焦点时收事件——**不能**用于全局快捷键捕获（N12）。
- `Window.Update(fn)`（content.go:190）= `postMain(func(){ fn(); w.contentChanged() })`：
  主线程执行 + 请求重绘，v5 的"goroutine 取数 → Update 回填"用法成立。
- `State.ShowCompletions`/`ShowHover` 无锁，主线程调用正确。
- 默认键位：mac `Alt+Left/Right`=MoveWord，Win/Linux=MoveSubword；
  `F12`=GoToDefinition，`Ctrl+Space`=ShowCompletions，`Cmd/Ctrl+K Cmd/Ctrl+I`=ShowHover。

### oneo-me/onevra
- 基于 MyGo v0.10.0 的主题控件库，无编辑器/LSP/引用列表组件。不引入。

### 第三方协议层（已拉源码核实）
- 采用 `github.com/sourcegraph/jsonrpc2`（HEAD 源码已读）：
  - `NewBufferedStream(conn, codec)`（stream.go）+ **`VSCodeObjectCodec`**
    （LSP 的 Content-Length 帧读写，选型正确）；
  - `NewConn(ctx, stream, h Handler, opts...)`、`Conn.Call(ctx, method, params, result, opts...)`、
    `Conn.Notify`、`Conn.DispatchCall(...)(Waiter, error)` + `Waiter.Wait(ctx, result)`、
    `Conn.DisconnectNotify()`、`Conn.Close()`（conn.go）；
  - `Waiter.Wait` 用 `select` 等 `ctx.Done()` 或 `call.done`——**原生支持取消**；
  - `Handler` 接口（`jsonrpc2.go`）官方警告：handler 执行期间连接不处理其它请求/响应，
    **等待响应的 handler 必须异步**；提供 `AsyncHandler(h)` 包装（async.go）。
  - go.mod：`go 1.12`，`require github.com/gorilla/websocket v1.5.3`（stdio 用不到，
    `go get` 必然带入，N13；spike 时确认依赖树）。
- **不引入 `go-lsp`**（N20）：其结构体缺 LSP 3.17 新字段（`insertTextMode` 等）、
  `Hover.MarshalJSON` 自定义处理；本次用精简自定义消息结构覆盖所需字段即可，
  同时少一个依赖。
- **实施退路（N6）**：若 `jsonrpc2` API 不顺手或 websocket 依赖不可接受，
  改为手写 Content-Length 帧（约 100 行；`VSCodeObjectCodec` 核心逻辑可参考）。
  无论哪条，`internal/lsp` 对外接口不变。

### zpad 现状（四轮审查补充）
- 每个标签一个 `editor.State`（Tab，app.go:29），同一 `*Document` 可跨栏共享 Buffer。
- `revealHit`（search.go:781）只支持已打开文档。
- `addDocumentAtMode`（app.go:653）有三条返回分支（已打开 / preview 替换 / 新建），
  **不返回 Tab**；调用点 4 处（actions.go:191/307、app.go:640/646，N16）。
- `loadPaths` 成功回调顺序 `{endLoading(path); addDocumentAtMode(...)}`（actions.go:305），
  **endLoading 在前**——必须调换（N11）。
- `endLoading`（actions.go:173）有 4 处在 `read()` **goroutine** 中直接调用
  （actions.go:278/285/292/301），不在 `onUI` 内——挂主线程 map 会数据竞争（N10）。
- **已有 app 级快捷键派发机制（N12）**：`handleAppShortcuts`（shortcut.go:369，view.go:43 调用）、
  `handleEditorShortcut`（shortcut.go:383，经 editorInput 先于默认键）、
  `shortcutsAllowed()`（shortcut.go:361，浮层屏蔽）。
- `findDocument` 按 `doc.Path` 比较（app.go:588）；`Document.ID` 不稳定（未命名 `untitled-N`、
  重命名会改：fileops.go:118、close.go:329、actions.go:700）。
- 诊断位移语义：`SetDiagnostics(version, ds)` 用 `entriesSince(version)`，version 应是
  **诊断产生时的 buffer 版本**。
- `settings.normalize()`（settings.go:165）负责旧设置兜底。
- VS Code 默认键：Go Back `Alt+Left`、Go Forward `Alt+Right`、Go to References `Shift+F12`。

---

## 全局基础决策（贯穿所有里程碑）

### A. 稳定的文档 key
统一用 `doc.Path`（绝对路径），Windows 比较用 `strings.EqualFold`，否则用 `*Document` 指针。
**禁止**用 `Document.ID` 做 LSP URI、搜索去重或导航历史 key。`Path == ""` 的未命名文件不启用 LSP。

### B. `revealLocation` 统一跳转原语（M1 第一个提交，单独测试锁定）
```go
type revealRequest struct {
    path string; line int; col int; selLen int; version uint64; used bool
}
pendingReveal map[string][]revealRequest // 仅主线程访问
```
- **改 `addDocumentAtMode` 返回 `*Tab`**（N1/N16）：三条分支都返回最终 Tab（preview 替换返回新 Tab）；
  `addDocument` 内 2 处调用忽略返回值。
- **成功路径调换顺序（N11）**：`loadPaths` 的 `onUI` 回调改为
  ```go
  tab := a.addDocumentAtMode(paneIdx, doc, false) // reveal 固定普通标签，preview=false
  a.flushReveal(path, tab)
  a.endLoading(path)
  ```
- **失败清理只在主线程（N10）**：不挂 `endLoading`（它在 goroutine 也会调用）；
  合并进 `loadPaths` 失败分支的主线程出口 `reportOpenFailures`。`dropReveal` 对 `used==true` 幂等。
- `beginLoading` 去重跳过时：登记前检查 `loadingPaths[path]`，已在处理中只登记不重复请求；
  若没有进行中的流程则报错并清理。
- `revealLocation(req)`：`findDocument` 命中 → 对应 Tab `Select`/`GoTo` + `focusEditor`；
  否则登记 pendingReveal 并 `openInPane`。同文件多位置 FIFO（最终停在最后一个，需测试）。
- 这是 M3/M4/M5 的基础，M1 必须先做对。

### C. 快捷键派发：复用现有机制，不新建（N12）
- `Alt+Left/Right` 只需加入 `shortcutDefs`（scope `shortcutApp`）：
  编辑器焦点经 `editorInput`→`handleEditorShortcut` 先于默认键拦截；
  其它焦点经 `handleAppShortcuts` 在 View 顶层用 `c.Shortcut` 派发；
  浮层打开由 `shortcutsAllowed()` 屏蔽（符合预期）。
- 按键冲突（已核实）：mac `Alt+Left/Right`=MoveWord，Win/Linux=MoveSubword；
  作为 app 级动作覆盖（同 VS Code），设置面板提示但允许覆盖。

### D. 版本与 State 一致性（M3）
- LSP 按 **URI** 管理，每文档维护 `syncedVersion`；`didChange` 只在版本变化时发。
- 请求带 `reqVersion` + `stateToken`（`*editor.State` + 代际号）；
  回填前若 `buf.Version() != reqVersion` 或 token 失效 → 丢弃（debounce 会自然重触发）。
- 诊断（N7）：**优先用 `publishDiagnostics` 通知自带的 version**（MyGo 的 `entriesSince`
  正是为位移旧版本诊断设计），缺失才用 `syncedVersion`；都无法确认则整批丢弃。
- 诊断推送遍历 `tabForDocument` 的所有标签（活动栏+非活动栏）。
- **请求取消（N19/N21）**：每个请求用 `context.WithCancel` + `Conn.DispatchCall`/`Waiter.Wait(ctx)`
  （原生取消）；debounce 新请求时 `cancel()` 上一个 + 递增代际号；已返回的结果仍由代际号校验
  （ctx 取消不会让已返回的 Wait 失效）。

### E. 配置、进程安全与路径变化（M2）
- `lspEnabled` 默认 `false`；`lspServers map[string]string` 手动填；`settings.normalize` 兜底。
- `exec.Command(name, args...)`，不 `sh -c`；按 PATH 查找。
- 失败提示（N5）：按 `(语言, 命令)` 记录 `lastErrorKey`，同类失败只提示一次；
  后台自动启动失败静默写入 `zpad.log` 并在设置面板显示状态；
  只在用户主动触发 LSP 功能或点「重新连接」时弹 toast。
- **路径变化同步（N4）**：在 `finishRename`（fileops.go:110）、saveAs（actions.go:700）、
  批量保存（close.go:329）改 `doc.Path` 处调用 `lspMgr.renameDocument(oldPath, newPath)`：
  发 `didClose(old)` + `didOpen(new)`；草稿恢复重建的文档按当前 Buffer 快照重新 `didOpen`。

### F. 遍历与解析的归属（N8/N15）
新建 `internal/files/walk.go`：
```go
func WalkTextFiles(root string, cancel <-chan struct{}, fn func(path string) bool) error
```
- 跳过规则与 `.gitignore` 解析都放这里；`Tree.shouldSkip`（tree.go:93）复用同一常量/函数；
- `cancel` 从 `searchGen` 传导；文件总数上限 10,000（超出截断并提示）；串行读取，测慢再加 worker；
- `files.Tree` 仍只服务侧栏缓存。

### G. 协议层实现约束（v5 新增，N17/N18/N20）
- `NewConn(ctx, stream, jsonrpc2.AsyncHandler(h), ...)`（N18）：handler 执行期间连接不处理其它
  请求；gopls 会主动发 `workspace/configuration`、`client/registerCapability` 等，
  handler 内需要回 `Call` 时必须开独立 goroutine，否则死锁。
- `VSCodeObjectCodec.ReadObject` 忽略 `Content-Type` 等头（N17）：对 gopls 够用，
  但 **spike 必须用本机 gopls 真实跑一次 initialize 收发**（非仅 mock）验证。
- 精简自定义消息结构（N20）：不引入 go-lsp；只定义所需字段的 struct，
  用 `json.RawMessage` 承载未知扩展字段。

---

## 里程碑

### M1 — 工作区搜索 + 统一跳转原语

文件：`internal/app/search.go`、`search_ui.go`、`actions.go`、`app.go`、
`internal/files/walk.go`（新增）、`locales/*.json`、`docs/README.md`、`CHANGELOG.md`、测试。

步骤：
1. **先提交 `revealLocation` 原语**（全局基础 B）：改 `addDocumentAtMode` 返回 `*Tab`、
   成功路径调换 `endLoading` 顺序、失败清理移入主线程 `reportOpenFailures`、
   pendingReveal 的 FIFO 与 `used` 标记；`ui.Tester` + `-race` 验证
   「已打开 / 未打开异步打开 / preview 替换 / 打开失败取消」四种情况，
   并验证 reveal 固定普通标签。
2. `searchInput`/`searchHit`/`searchRow` 携带 `path` 与可选 `doc`；
   `searchRow.key()` 统一生成（`search_ui.go:231-233` 同步改，不为空不重复）。
3. 去重（A）：扫描前构造 `openPaths map[string]*Document`（按 `doc.Path`，Windows EqualFold）。
   命中已打开文档用其 Buffer 快照（保留未保存内容），跳过磁盘读取；未打开才读磁盘。
4. 磁盘读取：`files.WalkTextFiles`（F）：
   - 排除 `.git`/`node_modules`/隐藏文件；
   - `.gitignore` 简化边界：只解析根及文件所在目录链的文件；支持空行、`#`、相对目录的 `/` 前缀、
     `/` 后缀目录、简单 `*` / `?`（不跨 `/`）、`!` 否定、`**` 作任意层级前缀；
     不处理字符类、转义、全局 excludes、符号链接；
   - `os.Stat().Size() > 20MB` 跳过；`isBinary`（document.go:492）判二进制；
     `encoding.DetectAndDecodeOwned`（document.go:332）解码；不复用 `sniffOpenable`。
5. 扫描在 goroutine，受 `searchGen`/`cancel`/`searchMaxPerFile`/`searchMaxTotal` 约束，
   `a.onUI` 回主线程。
6. 面板文案随工作区状态变化，进 catalog。
7. 测试：纯逻辑覆盖递归跳过、`.gitignore`（含 `!`）、编码解码、二进制/大文件、截断、
   正则、去重、cancel 传播与文件上限；`ui.Tester` 覆盖搜未打开文件→回车→打开定位；
   回归未保存内容优先、无工作区不变、取消时 pendingReveal 清理（`-race`）。

验收：`Ctrl+Shift+F` 搜到未打开文件并打开定位；已打开文档未保存内容被搜到且不重复；
`pendingReveal` 无悬挂、无数据竞争。

### M2 — LSP 客户端核心（纯逻辑包）

新增 `internal/lsp/`。

**第一步 spike（N6/N13/N17）**：
1. `go get github.com/sourcegraph/jsonrpc2` + `go mod tidy`，确认依赖树（websocket 可接受）；
2. 验证 `NewBufferedStream(os.Pipe(), jsonrpc2.VSCodeObjectCodec{})` + `NewConn` +
   `AsyncHandler` 的收发；
3. **用本机 gopls 真实跑一次 initialize 收发**（非仅 mock），确认 Content-Length 解析、
   gopls 主动请求（configuration/registerCapability）不会死锁；
4. 不通过则启用手写帧退路（参考 `VSCodeObjectCodec` 核心逻辑），对外接口不变。

实现：
1. `client.go`：stdio 进程管理、initialize/initialized/shutdown/exit、请求 ID 分发、
   通知处理、超时取消；`exec.Command(name, args...)`；`AsyncHandler`（N18）。
2. `protocol.go`：URI 转换（路径 ↔ `file://`，Windows 盘符与空格转义）、
   UTF-16 ↔ UTF-8 偏移/行列转换（中文/emoji/CRLF）、精简消息结构（N20）。
3. `server.go`：按语言 id 查 `lspServers`（本次 `"go": "gopls"` 验证），默认不启用；
   多语言通用结构；失败状态与重新连接（E/N5）。
4. `documents.go`：`didOpen`/`didChange`/`didClose`/`didSave`；key 用 `doc.Path`（A）；
   `syncedVersion`；goroutine 读快照；`renameDocument`（E/N4）。
5. `features.go`：completion/hover/definition/references/callHierarchy/incomingCalls/
   implementation；结果转 MyGo 类型并保留来源 version 与 URI。
6. `diagnostics.go`：按 URI + 版本缓存 `publishDiagnostics`，供 M3 推送（D/N7）。
7. 测试：mock server 验证握手、同步、各请求、通知、进程退出、超时、另存为后的 URI 更新（N4）；
   gopls 真实 initialize（spike 项纳入回归）；偏移转换单测；`settings.normalize` 兜底。

### M3 — 编辑器接线与诊断/补全/悬浮/定义

文件：`app.go`、`shortcut.go`、`view.go`、新建 `internal/app/lsp_ui.go`、`settings_ui.go`（N14）。

1. 挂回调（仅 `Path != ""`、非只读、<20MB、<50 万行、有语言）：
   - `OnCompletion`：debounce（自动 100–150ms，`Explicit` 立即）；
     **每个请求 `context.WithCancel` + `DispatchCall`/`Waiter.Wait(ctx)` + 代际号双重校验（N19/N21）**；
     带 `reqVersion`+`stateToken`，过期/失效丢弃；goroutine → `win.Update` → `ShowCompletions`。
   - `OnHover`：短 debounce（~100ms），同样取消 + 版本 + token。
   - `OnDefinition`：**压栈时机（N3）**——拿到第一个目标 Location 后、真正 `revealLocation` 之前，
     压入「发起跳转时的光标位置快照」（`doc.Path`+`editor.Pos`+`Selection`）；
     多 Location 取第一个；失败/超时/空结果**不压栈**。跳转走 M1 的 `revealLocation`。
2. 诊断：遍历所有显示该文档的 Tab 调 `SetDiagnostics(version, ds)`（D/N7）。
3. 生命周期：`BeforeQuit` shutdown 所有 server；设置变更重启相关 server；
   失败按 E/N5 处理；设置面板增加 LSP 开关、各语言命令输入框、错误状态与重新连接按钮
   （`settings_ui.go`，复用 700×640 卡片分组）。
4. 测试：mock server 驱动 `ui.Tester` 验证补全、hover、诊断下划线、
   定义跳转（同文件/跨文件未打开）、过期请求取消与丢弃、多标签诊断推送、
   "失败不压栈"与"另存为后 URI 更新"。

### M4 — 引用 / Callers / 实现列表

1. 新增「符号引用」浮层（仿 `searchModal`）：
   - 数据源：`references`（含 `includeDeclaration`）、`callHierarchy/incomingCalls`、
     `implementation`；
   - 结果 `{path,line,col,preview}`，按文件分组，`↑/↓`、`↵`、`Esc`；
     点击行走 `revealLocation`（含未打开）；上限 1000 条、行截断、空结果/错误文案进 catalog。
2. 入口：右键菜单 `editor.State.ContextMenu`（state.go:132）加
   「查找引用 / 查看调用者 / 查看实现」；`Shift+F12` 走同一浮层。
3. 测试：mock server 返回多文件位置，验证列表、跳转（含未打开）、空结果、超时。

### M5 — 导航历史（VS Code 默认键，复用现有派发）

文件：`shortcut.go`、新建 `navigation.go`、`locales/*`、
`docs/14-keyboard-shortcuts.md`、`docs/README.md`、`CHANGELOG.md`。

1. `navBack`/`navForward []navLocation`，`navLocation{path, sel, doc}`（用 path，不用 ID）。
2. 压栈按 M3-1（N3）时机；M4 引用跳转前同样处理；清空 `navForward`（浏览器式）。
3. 快捷键：`shortcutNavigateBack` 默认 `Alt+Left`、`shortcutNavigateForward` 默认 `Alt+Right`，
   scope `shortcutApp`（复用现有派发，不新建机制）；`run` 调 `navigateBack/Forward` →
   `revealLocation`；文档关闭跳过；back/forward 自身不压栈。
4. 测试：跳转→返回→光标回原位；前进；关闭目标容错；改键生效；
   `ui.Tester` 验证编辑器/侧栏/浮层打开三种焦点下的 `Alt+Left` 行为。

### M6 — 文档、发布与验收

- 新增 `docs/15-lsp.md`：功能、配置、支持语言、快捷键，并写明**已知限制**：
  不解析全局 gitignore/符号链接、无 include/exclude 输入框、
  LSP 只做补全/悬浮/诊断/定义/引用（不做格式化/重命名/代码动作/语义高亮/inlay）、
  导航历史不跨会话、诊断版本不明时整批丢弃、
  `jsonrpc2` 的 `VSCodeObjectCodec` 忽略 Content-Type 头（N17）。
- 更新 `docs/README.md` 索引与增补表、`CHANGELOG.md`。
- 文案进 `locales/en.json` + `zh-Hans.json`，`go tool mygo generate`。
- 验证：`go test ./... && go vet ./... && go build ./... && go tool mygo build`；
  M1 用 `-race` 验证 pendingReveal 无数据竞争。
- 分支纪律：从 `main` 新建功能分支，全部改动在分支上，最后 merge 回 main（禁止直接提交 main）。

---

## 关键文件清单

| 文件 | 改动 |
| --- | --- |
| `internal/lsp/{client,protocol,server,documents,features,diagnostics}.go` | 新增：LSP 客户端与协议层（jsonrpc2 + 精简消息结构） |
| `internal/app/search.go`、`search_ui.go` | 工作区搜索；结果结构支持路径；统一 key |
| `internal/app/actions.go`、`app.go` | `addDocumentAtMode` 返回 Tab；成功路径调换顺序；失败清理入 `reportOpenFailures`；`pendingReveal`/`revealLocation` |
| `internal/files/walk.go` | 新增：工作区遍历、跳过规则、`.gitignore` 解析、cancel、上限 |
| `internal/app/lsp_ui.go`、`navigation.go` | LSP 接线、引用浮层、导航历史 |
| `internal/app/shortcut.go`、`menu.go` | 新快捷键（复用现有派发）、菜单项 |
| `internal/app/settings_ui.go` | LSP 开关、命令输入、错误状态、重新连接（N14） |
| `internal/app/fileops.go`、`close.go` | 路径变化处调用 `lspMgr.renameDocument` |
| `internal/settings/settings.go` | `lspEnabled` / `lspServers` + normalize 兜底 |
| `locales/*.json`、`locales/catalog_gen.go` | 新文案与 generate |
| `docs/15-lsp.md`、`docs/14-keyboard-shortcuts.md`、`docs/README.md`、`CHANGELOG.md` | 文档 |

## 已确认决策（用户批准）

1. 协议层：`sourcegraph/jsonrpc2` + **精简自定义消息结构（不引入 go-lsp）**；
   保留手写帧退路（N6），记录 websocket 依赖（N13）。
2. 架构支持多语言，本次先以 Go（`gopls`）验证。
3. server 完全手动配置、默认不启用、无内置默认命令。
4. 补全 debounce（自动 ~100–150ms，显式立即）；hover 短 debounce。
5. `Alt+Left/Right` 冲突由 app 级动作覆盖（同 VS Code），提示但允许覆盖；复用现有派发。
6. 工作区搜索过滤：VS Code 简化版——排除 `.git`/`node_modules`/隐藏文件 + 简易 `.gitignore`；
   非二进制且 <20MB 都搜；不引入 ripgrep，无 include/exclude 输入框。

## 四轮审查修补清单

| 问题 | 修补位置 |
| --- | --- |
| P0-1 快捷键派发 | 全局基础 C / M5（N12：复用现有机制） |
| P0-2 异步定位闭环 | 全局基础 B / M1-1（N1/N2/N10/N11） |
| P0-3 去重与稳定 key | 全局基础 A / M1-3 |
| P0-4 版本一致性 | 全局基础 D / M2-4,6 / M3-1（N7） |
| P0-5 多 State | 全局基础 D / M3-2 |
| P0-6 进程安全 | 全局基础 E / M2-1,3（N5） |
| P1-1 gitignore 边界 | M1-4（解析归 F） |
| P1-2 复用 isBinary/encoding | M1-4 |
| P1-3 列表 key | M1-2 |
| P1-4 debounce/Explicit | M3-1（N19/N21：ctx 取消+代际号） |
| P1-5 normalize 兜底 | 全局基础 E / M2-7 |
| N1–N16 | 见 v4 清单（均已在全局基础/M1–M6 中落实） |
| N17 Content-Type 头忽略 | 全局基础 G / M2 spike / M6 限制 |
| N18 Handler 阻塞死锁 | 全局基础 G / M2-1（AsyncHandler） |
| N19 取消机制不统一 | 全局基础 D / M3-1（DispatchCall+ctx cancel+代际号） |
| N20 go-lsp 字段不全 | 全局基础 G / M2-2（精简结构，不引入 go-lsp） |
| N21 Waiter 原生取消 | 全局基础 D / M3-1（DispatchCall+Wait） |

按 M1 → M6 顺序实施。M1 第一个提交只做 `revealLocation` 原语并用 `ui.Tester` + `-race` 锁定；
M2 先做 spike（含 gopls 真实 initialize 验证），通过后再实现客户端核心。
