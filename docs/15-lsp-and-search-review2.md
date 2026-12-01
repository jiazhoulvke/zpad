# 方案二次审查（针对 v2 修订稿）

审查对象：`15-lsp-and-search-plan.md` v2。方法：逐条验证 v2 修补是否真正可执行，
并检查 v2 自身引入的新假设。结论：**v2 修补方向正确，但仍有 5 个新发现的阻断性问题、
4 个需要收窄的设计点。修补后才能进入 M1。**

---

## 一、新发现的阻断性问题（v1 审查未覆盖）

### N1（P0）`revealLocation` 挂到 `loadPaths` 完成回调的方案，在「已打开文档」路径上不闭环
**证据**：`addDocumentAtMode`（app.go:653）有三条返回路径：
1. 文档已在 pane 中：直接 `p.active=i; return`；
2. preview tab 替换：`replacePreviewTab; return`；
3. 新建 tab：append + return。
`loadPaths`（actions.go:305）的 `a.onUI` 回调是
`{ a.endLoading(path); a.addDocumentAtMode(paneIdx, doc, preview) }`，
**`addDocumentAtMode` 不返回新建的 Tab**。v2 说「在 `addDocumentAtMode` 之后 flushReveal」，
但 flushReveal 拿不到 Tab，只能重新 `findDocument` + `tabForDocument`——这在多数情况可用，
但 preview tab 替换会**丢弃原文档**，若原文档正是 pendingReveal 的来源，定位会落到错误标签。
**修补**：让 `addDocumentAtMode` 返回 `*Tab`（或在内部直接调用 `flushReveal(path, tab)`），
在三条返回路径上都把最终 Tab 传出来；flushReveal 用该 Tab 定位，不再重新查找。

### N2（P0）`pendingReveal` 在「打开被用户取消」时没有统一的失败出口
**证据**：`loadPaths` 的失败分支有 4 处 `a.endLoading(path); continue`
（sniffOpenable 失败、超大文件确认取消、只读确认取消、loadDocument 失败），
另有 `beginLoading` 去重导致 `openPaths` 直接跳过。v2 只说「失败/被取消也要 dropReveal」，
但没有挂钩点。
**修补**：把清理集中到 `endLoading` 的末尾统一 `dropReveal(path)`——所有失败路径都经过它；
成功路径在 `flushReveal` 后 `endLoading` 会变成 no-op（幂等）。
注意 `beginLoading` 跳过时 `openPaths` 没调 `endLoading`，需确认此时是否已有其他流程会完成打开；
若不能保证，应在登记 pendingReveal 时检查 `loadingPaths[path]`，已在处理中则只登记不重复请求。

### N3（P0）LSP 请求在 `OnDefinition` 回调中同步记录导航历史，但跳转是异步的
**证据**：`OnDefinition func(offset int)` 在编辑器主线程触发；v2 M5-2 说
「在 `OnDefinition` 与 M4 引用跳转之前压栈当前位置」。但 LSP 跳转要 goroutine 往返，
期间用户可能继续编辑/切标签。若压栈的是「当前位置」，而用户此时又触发了别的跳转，
历史会被污染。更严重的是：`OnDefinition` 也可能返回**多个** Location（LSP 定义可多位置），
v2 没有定义选哪个。
**修补**：
- 压栈时机改为「决定要跳、拿到第一个目标 Location 之后、真正 `revealLocation` 之前」，
  并记录**发起跳转时的光标位置快照**（`doc.Path` + `editor.Pos` + `Selection`）；
- 多 Location：取第一个，其余可放到引用浮层（或按 VS Code 行为直接跳第一个）；
- 若 LSP 请求失败/超时/返回空，**不压栈**。

### N4（P0）LSP 服务端按 URI 管理，但「同一路径多个 Document 实例」的情况未处理
**证据**：`Document` 可被重命名/另存为（`fileops.go:116-123` 改 `ID`/`Path`），
会话恢复时也可能重建 Document（`session.go`/`drafts.go`）。同一绝对路径在某一时刻只有一个 Document，
但**路径会变化**：用户打开 LSP 后把文件另存为，URI 必须跟着变，否则服务端仍认为旧文档打开。
v2 的 `documents.go` 用 `doc.Path` 做 key，但没说路径变化时发 `didClose`(old) + `didOpen`(new)。
**修补**：在 `fileops.go` 改 `doc.Path` 的位置（`fileops.go:116`、`close.go:329`、
`actions.go:700`）调用 LSP manager 的 `renameDocument(oldPath, newPath)`；
无法感知的重建路径（草稿恢复）在 LSP 启用时以「当前 Buffer 快照」重新 `didOpen`。

### N5（P1）`gopls` 未在 PATH 中时，`exec.Command` 的失败处理与「默认不启用」冲突
**证据**：本机 `gopls` 在 `/d/go/bin/gopls`（在 PATH 里），但用户机器不一定。
v2 要求失败 toast + 设置面板错误状态。若用户填了命令但 spawns 失败，
反复进入设置面板/每次保存都弹 toast 会骚扰用户。
**修补**：每个 (语言, 命令) 组合的失败只提示一次（记录 `lastErrorKey`），
且只在「用户主动触发 LSP 功能」或「设置面板点重新连接」时提示；后台自动启动失败静默记录到日志
（`zpad.log`）并在设置面板显示状态。

---

## 二、需要收窄的设计点（P1）

### N6. `jsonrpc2` 库的 Go 版本虽兼容，但依赖与维护状态需在实施前确认
`github.com/sourcegraph/jsonrpc2` 的 go.mod 是 `go 1.12`，依赖 `gorilla/websocket v1.5.3`。
项目 Go 1.27.4 兼容，但该库最近提交较早。实施前先验证：
- `go get` 后 `go mod tidy` 是否引入意外依赖；
- stdio stream 用法（`jsonrpc2.NewBufferedStream` + `NewConnection` + 自定义 Handler）是否在测试中跑通；
若 API 不顺手，回退到手写 Content-Length 帧（约 100 行）更可控——这一决策点建议保留为实施时的备选。

### N7. `SetDiagnostics` 的版本语义要再核对
`SetDiagnostics(version, ds)` 用 `entriesSince(version)` 位移诊断。v2 要求「服务端不带版本时用
`syncedVersion`，无法确认时整批丢弃」。`publishDiagnostics` 的 `version` 字段是可选的，
`gopls` 通常会带；但**诊断对应的文本版本是发起 `didChange` 时的版本，而不是收到通知时的当前版本**，
两者可能差多次编辑。MyGo 的位移机制正好处理这个——所以只要把通知携带的 version 原样传入即可，
不要「用 syncedVersion 覆盖」。v2 表述容易引起误解，需明确：**优先用通知自带的 version，
缺失才用 syncedVersion**。

### N8. `.gitignore` 解析放 `internal/files` 还是 `internal/app` 要定
v2 关键文件清单把 `.gitignore` 解析放在 `internal/files/tree.go`，但 `files.Tree` 是侧栏缓存，
搜索用的遍历是独立的一次性 walk。建议新建 `internal/files/walk.go`（`WalkTextFiles(root, fn)`），
把跳过规则与 `.gitignore` 解析放在那里，`Tree.shouldSkip` 复用同一套常量，避免两处规则漂移。

### N9. `pendingReveal` 的 key 用 path，但搜索结果可能指向「同一文件多个位置」
`revealLocation` 把请求按 path 排队，若用户快速点击同一文件的两个结果，
`flushReveal` 会依次定位两次，最终停在第二个——这符合预期，但要在测试里明确。
另外 LSP 定义跳转若目标就是当前已打开的文档，直接走 `findDocument` 分支，不经 pendingReveal。

---

## 三、v2 修补有效性评估

| v1 问题 | v2 修补 | 二次审查判定 |
| --- | --- | --- |
| P0-1 窗口级快捷键 | 全局基础 C + M5-4 | **不充分**：`App.View` 顶层 `HandleInput` 的具体落点未定；MyGo 的 `HandleInput` 是元素级，浮层打开时编辑器元素仍在树中，要注意浮层自身的输入优先。实施时需用 `ui.Tester` 明确验证 3 种焦点。 |
| P0-2 异步定位 | 全局基础 B + M1-5 | **不充分**：见 N1、N2。 |
| P0-3 去重与 key | 全局基础 A + M1-2 | 充分，但要补 `filepath.EvalSymlinks`/大小写平台差异（Windows 路径比较应 `strings.EqualFold`） |
| P0-4 版本一致性 | 全局基础 D | 需修正表述：见 N7。 |
| P0-5 多 State | 全局基础 D + M3-2 | 充分。 |
| P0-6 进程安全 | 全局基础 E | 需补 N5 的骚扰控制。 |
| P1-1 gitignore 边界 | M1-3 | 充分，但要按 N8 放对位置。 |
| P1-2 复用 isBinary | M1-3 | 充分。 |
| P1-3 列表 key | M1-1 | 充分。 |
| P1-4 debounce/Explicit | M3-1 | 充分。 |
| P1-5 normalize | M2-7 | 充分。 |

---

## 四、可行性再评估

- **总体可行**，但 M1 的 `revealLocation` 比 v2 描述的更侵入：要改 `addDocumentAtMode` 的返回值
  与 `endLoading` 的语义。建议把它作为 M1 的第一个提交，单独用测试锁定，再叠加搜索。
- **M2 的 `jsonrpc2` 是唯一外部依赖风险**，保留「手写帧」作为实施时的退路（N6）。
- **M3 的异步跳转污染历史（N3）是逻辑正确性的关键**，必须在编码前把「压栈时机」写死。
- **路径变化（N4）容易被遗漏**，建议在 M2 的 `documents.go` 测试里加「另存为后 URI 更新」用例。

## 五、建议的修订动作

1. 把 N1–N5 写入 v3 计划的全局基础 B/D/E 与 M1/M3/M5 对应步骤。
2. 把 N6–N9 写成实施约束与验收条目。
3. 修订后再开始 M1；M1 第一步先提交 `revealLocation` 原语与测试。
