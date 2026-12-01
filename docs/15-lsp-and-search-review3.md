# 方案三次审查（针对 v3 修订稿）

审查方法：验证 v3 修补所依赖的**机制假设**是否与代码/MyGo 实际一致。
结论：**v3 有 1 个基础假设错误（可大幅简化）、2 个 reveal 设计缺陷（必须修）、
4 个遗漏项。** 其余部分维持 v3。

---

## 一、基础假设错误：P0-1 的"窗口级派发"机制已经存在（N12，简化方案）

**证据**：
- `handleAppShortcuts`（shortcut.go:369）**已经存在**，在 `App.View` 顶层调用（view.go:43），
  用 `c.Shortcut(mods, key)` 派发 `activeAppShortcuts`（8 个现有 app-scope 动作全走这条路）。
  注释原文："A focused editor handles them first through its OnInput, so this is for the
  focus elsewhere; a native menu item's accelerator runs first of all."
- `handleEditorShortcut`（shortcut.go:383）遍历的是 `a.activeShortcuts`——**含全部 app+editor
  scope 动作**。即编辑器焦点时，app-scope 动作同样经 `editorInput` → `handleEditorShortcut`
  先于编辑器默认键被拦截。
- 浮层防护已有：`shortcutsAllowed()`（shortcut.go:361）在设置/关于/重命名等浮层打开时
  返回 false，屏蔽 app 动作。

**推论**：
1. v3 全局基础 C 的"新增 `handleAppShortcut` 在 View 最外层用 `ui.Element.HandleInput` 捕获"
   **不成立也不必要**——`HandleInput` 的文档明确只在元素持有键盘焦点时收事件
   （焦点在编辑器/浮层时外层容器收不到），机制选错；且现有 `handleAppShortcuts` 已完整覆盖。
2. `Alt+Left/Right` 实现**只需要把两个动作加进 `shortcutDefs`（scope `shortcutApp`）**：
   - 编辑器内：`editorInput` → `handleEditorShortcut` 先拦截（先于 DefaultBindings 的
     MoveWord/MoveSubword）；
   - 其它焦点：`handleAppShortcuts` 经 `c.Shortcut` 派发；
   - 浮层打开：`shortcutsAllowed()` 自动屏蔽（可接受，VS Code 同行为）。
3. M5 工作量从"新机制"降为"两个 shortcutDef + 测试"；全局基础 C 改写为
   "复用现有机制，验证三焦点场景"。

## 二、revealLocation 的两个设计缺陷（必须修）

### N10（P0）`dropReveal` 挂在 `endLoading` 有数据竞争
**证据**：`endLoading`（actions.go:173）不仅被主线程调用——`loadPaths` 的 `read()`
goroutine 里有 4 处**直接调用**（sniffOpenable 失败、超大文件取消、只读确认取消、
loadDocument 失败，如 actions.go:278/285/292/301，不在 `a.onUI` 内）。
`pendingReveal` 按 v3 设计是主线程数据（map，无锁）；`dropReveal` 挂进 `endLoading`
会在后台 goroutine 操作它，与 UI 线程竞争。
**修补**（三选一，建议 a）：
- (a) 不挂 `endLoading`；失败清理只在**主线程回调**处做：`loadPaths` 的失败分支本来就
  `a.reportOpenFailures`（onUI），把 `dropReveal` 合并进那里；或
- (b) `pendingReveal` 加自己的 mutex（复用 `loadingMu` 也可，语义混但可行）；或
- (c) 失败分支的 `endLoading` 调用点包一层 `a.onUI`（改动面大，不推荐）。

### N11（P0）成功路径的调用顺序会让 flushReveal 拿不到请求
**证据**：`loadPaths` 成功回调（actions.go:305-308）是
`a.onUI(func(){ a.endLoading(path); a.addDocumentAtMode(paneIdx, doc, preview) })`——
`endLoading` 在 `addDocumentAtMode` **之前**。若 `endLoading` 末尾挂 `dropReveal`（v3 B），
会先把 pendingReveal 删掉，随后的 flushReveal 拿到空请求，定位必然丢失。
**修补**：成功路径改为
```go
a.onUI(func() {
    tab := a.addDocumentAtMode(paneIdx, doc, preview)
    a.flushReveal(path, tab)   // 消费并定位
    a.endLoading(path)         // 此时的 dropReveal 只清"未被消费"的残留，幂等
})
```
即**调换顺序**：先 add + flush，再 endLoading。失败分支无 flush，dropReveal 正常清理。
flushReveal 需标记请求已消费，`dropReveal` 对已消费条目为 no-op。
另：`revealLocation` 打开未打开文件时应**固定为普通标签**（`preview=false`），
搜索结果/定义跳转的标签不该被下一次单击替换掉；v3 未说明，补入。

## 三、遗漏项

### N13 `jsonrpc2` 会带入 gorilla/websocket 依赖
`jsonrpc2` 的 go.mod `require gorilla/websocket v1.5.3`（stdio 用不到），`go get` 必然引入。
可接受（纯 Go、MIT、无传递编译负担），但要写进决策记录；spike 时确认 `go mod tidy`
后的依赖树无意外。若介意，手写帧退路的优先级应提高。

### N14 `settings_ui.go` 不在 v3 关键文件清单
LSP 开关、每语言命令输入框、错误状态行、「重新连接」按钮都要改 `settings_ui.go`
（700×640 卡片布局已有分组模式可循）。补入清单。

### N15 `WalkTextFiles` 缺取消与规模上限
- 签名应为 `WalkTextFiles(root string, cancel <-chan struct{}, fn func(path string) bool)`，
  `searchGen` 的 cancel 要传导进 walk，否则大工作区切换查询后旧扫描仍在跑；
- 大工作区可能上万文件：建议文件总数上限（如 10,000，超出截断并在面板提示）+
  串行读即可（现有 scanSnapshot 已很快；先不并发，测出慢再加 2–4 worker）。

### N16 `addDocumentAtMode` 改返回值影响 4 个调用点
actions.go:191/307、app.go:640/646（`addDocument` 内部两处，忽略返回值即可）。
改动面小，无风险，列出来是防遗漏。

## 四、v3 其余部分复核结果（维持）

| v3 章节 | 复核 |
| --- | --- |
| 全局基础 A（path key / EqualFold） | 成立 |
| 全局基础 B | 修 N10/N11 后成立；M1-1 的"第一个提交"策略保留 |
| 全局基础 D（版本语义，N7 修正） | 成立 |
| 全局基础 E（进程安全/N5、renameDocument/N4） | 成立；N4 的三个挂钩点（fileops.go:110、actions.go:700、close.go:329）已核实存在 |
| 全局基础 F（walk.go/N8） | 成立，补 N15 |
| M2（含 spike/N6） | 成立，补 N13 |
| M3（压栈时机/N3） | 成立 |
| M4 | 成立 |
| M5 | 按 N12 大幅简化 |
| M6 | 成立，补 N14 |

## 五、修订动作（v4）

1. 全局基础 C 重写：删除 `HandleInput` 方案，改为"复用 `handleAppShortcuts` +
   `handleEditorShortcut` 现有机制"；M5 相应简化。
2. 全局基础 B 修 N10（清理只挂主线程回调/加锁）与 N11（成功路径先 add+flush 再 endLoading）；
   补"revealLocation 固定普通标签"。
3. 关键文件清单补 `settings_ui.go`（N14）。
4. M1-4 补 N15（cancel 参数、文件数上限）；M2 补 N13（websocket 依赖记录）。
5. 其余维持 v3。修订后即可开工。
