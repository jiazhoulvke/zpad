# 方案审查与风险评估（15-lsp-and-search-plan.md）

审查结论：**方案整体可行，但存在 6 处必须修补的设计缺口、4 处需要明确的实现细节，
以及若干可接受的已知限制。** 修补后可进入 M1 实施。下文按严重程度排列，
每条都对照了当前代码的具体位置。

---

## 一、必须修补（P0）

### P0-1. `Alt+Left/Right` 只挂在编辑器 `OnInput`，在焦点不在编辑器时不生效
**证据**：`shortcut.go:383` `handleEditorShortcut` 又在 `editorInput`（`shortcut.go:400`）里调用，
而 `editorInput` 是 `editor.State.OnInput` 的回调（`vim.go`/`configureEditor`）。
非编辑器焦点（工具栏、侧栏、浮层、标签栏）时不会触发。
VS Code 的 navigateBack 是全局的，用户在搜索框/侧栏按 `Alt+←` 也应返回。
**修补**：导航动作必须走**窗口级**处理而不是 `OnInput`。两条路：
- (a) 在 `App.View` 顶层用 `ui.HandleInput`（像 `shortcutCaptureInput` 那样）捕获，
  再调用 `handleEditorShortcut` 的通用版；
- (b) 至少在 `shortcutDef` 的 `run` 之外，给 app-scope 动作加一个真正的窗口级派发点。
注意 `shortcuts_ui.go:225` 已有「与编辑器默认键冲突」提示，但那只影响录制，不影响运行时派发。

### P0-2. 工作区搜索结果跳转：异步打开文档后的定位链路没有闭环
**证据**：`openPaths`（`actions.go:183`）把未打开路径交给 `loadPaths`，后者在 goroutine 里读文件
（`actions.go:262` 起），完成后 `a.onUI` 打开标签。计划里写的 `pendingSearchReveal`
必须挂到**打开完成**那一刻，而不是调用 `openInPane` 之后。当前 `loadPaths` 没有这种回调钩子。
**修补**：
- 在 `App` 上加 `pendingReveal map[string]revealRequest`（key 用绝对路径），
  `openPaths` 的完成路径（`loadPaths` 里 addDocumentAtMode 之后、
  `endLoading` 之前）统一 `flushReveal(path, doc)`；
- 结果跳转时先查 `findDocument(path)`（同步命中就直接定位），
  否则登记 pendingReveal 再调用 `openInPane`；
- 失败/被取消也要清理 pendingReveal，避免悬挂。
这个机制同时是 M3 的 `OnDefinition`（可能跳到未打开的文件）和 M4 引用列表跳转所必需，
必须在 M1 一次做对。

### P0-3. 打开文档与工作区文件的重复结果没有去重规则
**证据**：`findDocument` 按 `doc.Path` 比较（`app.go:591`）。工作区遍历会把已打开的文件也列出来。
若两边都扫，同一文件会出现两组结果；若只扫磁盘，则丢失未保存内容。
**修补**：扫描前先构造 `openPaths := map[string]*Document`（用绝对路径），
遍历工作区时：
- 命中已打开文档 → 跳过磁盘读取（用其 Buffer 快照，保留未保存内容）；
- 否则才读磁盘。
注意 `Document.ID` 不可靠：未命名文件是 `untitled-N`（`document.go:397`），
重命名/另存为时会改（`fileops.go:118`、`close.go:329`），
所以去重与 LSP 的 key 都必须用 `doc.Path`（非空时）或 `Document` 指针，不能用 ID。

### P0-4. LSP 文档 URI 与 `didChange` 版本对不上未保存内容
**证据**：`Buffer.Version()` 每次编辑递增，但 `didChange` 的版本号必须和 LSP 服务端看到的版本严格一致；
`SetDiagnostics(version, ds)`（`state.go:453`）会用 `entriesSince(version)` 位移旧诊断，版本错会导致
诊断错位或整批丢弃。UTF-16 偏移转换也必须基于**当前快照**。
**修补**：
- 为每个 URI 维护 `lastSyncedVersion`；只在版本真正变化时发 `didChange`；
- 请求（completion/hover/definition）发出时带上当时的 version，
  回包时若 `buf.Version() != reqVersion`，丢弃或按新偏移转换后重发（建议丢弃 + debounce 重触发）；
- 诊断到达时记录其携带的版本，若服务端没有版本字段则用 `lastSyncedVersion`；
- 注意 `didSave` 不改变 Buffer 版本，但服务端可能重读磁盘，需要明确同步策略。

### P0-5. 多标签共享 `*Document` 的诊断/补全状态没有归属模型
**证据**：`Tab` 各自持有 `editor.State`（`app.go:29-31`），同一文档可在两栏各开一个标签；
`OnCompletion`/`OnHover` 挂在 State 上，请求回调的 `start`/`offset` 是 buffer 偏移，
但回填时若标签已关闭或切换，`ShowCompletions` 会打到一个失效的 State。
**修补**：
- LSP 客户端按 **URI** 管理（不是按 Tab/State），每个请求带一个 `stateToken`
  （如 `*editor.State` 指针 + 代际号），回填前校验：token 仍属于当前文档且 State 未被回收；
- 诊断推送遍历所有 `tabForDocument(doc)` 的标签（活动栏 + 非活动栏），
  而不是只推当前标签；两个标签的光标不同，补全列表必须各自回填。

### P0-6. `lspServers` 手动配置命令存在进程安全与启动失败处理缺口
**证据**：设置里填的是任意字符串命令，直接 `exec.Command` 会有注入风险（虽然本地用户自填），
且 server 不存在/启动即退出/输出非 LSP 数据时，当前方案没有失败可见性；
`main.go` 里 `log.Fatal` 式的处理不能用于用户配置错误。
**修补**：
- 解析命令为 `exec.Command(name, args...)`，**不要** `sh -c`；用 `PATH` 查找；
- 启动失败、进程退出、initialize 超时/错误 → 通过 `a.SetErrorToast` 反馈一次，
  并在设置面板该语言行显示错误状态（而非静默）；
- 加一个「重新连接」动作（菜单或设置按钮），避免用户改配置后必须重启。

---

## 二、需要明确的实现细节（P1）

### P1-1. VS Code 参考的「简化版 .gitignore」边界要写死，否则范围会蔓延
计划只说「简易解析」。建议明确限定：
- 只解析工作区根的 `.gitignore` 和文件所在目录链上的 `.gitignore`；
- 只支持：空行、`#` 注释、以 `/` 开头（相对该 `.gitignore` 目录）、以 `/` 结尾（目录）、
  `*` 和 `?` 的简单匹配（不跨 `/`）、`!` 否定、以及 `**` 仅作为「任意层级」的前缀处理；
- 不处理：字符类 `[abc]`、转义、全局/核心 excludes、子模块 `.git` 文件。
若实现成本高于收益，可退化为「只解析根目录 `.gitignore`」，并在文档里写清限制。

### P1-2. 工作区搜索的 20 MB / 二进制判断复用现有函数
`sniffOpenable`（`document.go:205`）会拒绝二进制，但它同时做 `hardMaxFileBytes`（200 MB）与弹窗无关的检查；
`isBinary`（`document.go:492`）只查前 8 KB 的 NUL 字节。建议直接复用 `isBinary` + `os.Stat().Size() > 20MB`，
不要复用 `sniffOpenable`（它会把 UTF-16 误判为二进制的逻辑与打开流程耦合）。
另外 UTF-16/GB18030 用 `encoding.DetectAndDecodeOwned`（`document.go:332`）已在用，直接复用。

### P1-3. 搜索结果结构的改动要保证旧测试与旧行为不回归
`searchRow`/`searchHit`（`search.go:43-61`）被 `search_ui.go:231-233` 用作列表 key
（`"file:"+row.doc.ID`、`"match:%s:%d:%d"`）。改成路径后必须同步改 key，
且未打开文件的 key 不能为空/重复。建议 `row.key()` 统一生成。

### P1-4. 补全 debounce 的代际号要与「显式触发」区分
`CompletionRequest.Explicit`（`lsp.go:19`）是有意义字段：显式 ⌃Space 应跳过 debounce，
但仍要走代际号丢弃。建议 `sourcegraph/jsonrpc2` 的 `CallAsync` 返回 cancel，
debounce timer 与请求 cancel 都要在 `win.Update` 回调里校验 token。

### P1-5. 不在计划中的「配置项校验」需要补
`settings.normalize()`（`settings.go:165`）会对老版本设置文件的非法值兜底；
新增 `lspEnabled`/`lspServers` 后也要在这里校验（`map` 值去空、命令去重），
否则用户旧 `settings.json` 里手工加的脏值会让 LSP 反复启动失败。

---

## 三、可接受的已知限制（建议写进文档，不阻断实施）

1. **不解析全局 gitignore、不处理符号链接**：与 VS Code 完整实现有差距，但对轻量编辑器合理。
2. **不提供 include/exclude 输入框**：用户已确认简化版。
3. **LSP 只做补全/悬浮/诊断/定义/引用**：不做格式化、重命名、代码动作、语义高亮、
   inlay hints（MyGo 有 `SetInlays` 但本次可先不接）。
4. **导航历史不跨会话持久化**：重启即清空，符合 IDE 惯例。
5. **诊断版本丢失时整批丢弃**：宁可少显示也不错位。

---

## 四、可行性结论

- **技术可行性**：高。MyGo v0.10.0 的 LSP 消费端 API 齐备，且已有官方接线示例；
  `internal/lsp` 与 UI 解耦，可独立单测；`jsonrpc2` 是成熟的 stdio JSON-RPC 库。
- **主要风险集中在“胶水层”**：异步打开后的定位（P0-2）、共享文档的多 State 回填（P0-5）、
  版本一致性（P0-4）。这三个必须在 M1/M3 用 mock server + `ui.Tester` 重点覆盖。
- **工作量**：M1 与 M5 风险较低；M2/M3/M4 因协议与并发，需分小步提交，每步可跑 `go test ./...`。

## 五、建议的修订动作

1. 在计划里补入 P0-1 ~ P0-6 的设计修订（尤其 P0-2 的 `pendingReveal` 闭环与 P0-3 的去重）。
2. 把 P1-1 ~ P1-5 写成验收条目。
3. 把「已知限制」写进 `docs/15-lsp.md`，避免用户误解。
4. 修订完成后再开始 M1 编码。
