# 方案四次审查（结合依赖库实际代码）

审查方法：拉取并阅读 `github.com/sourcegraph/jsonrpc2` 实际源码、
MyGo v0.10.0 的 `Window.Update`/editor API，验证 v4 对依赖的假设。
结论：**v4 的协议层选型可行但有 4 个必须修的实现细节，另有 1 个简化机会。**

---

## 一、依赖库实际代码核实结论

### jsonrpc2（github.com/sourcegraph/jsonrpc2 HEAD）
- `NewBufferedStream(conn io.ReadWriteCloser, codec ObjectCodec) ObjectStream`——
  **确实有 `VSCodeObjectCodec`**（`stream.go`），实现 LSP 的 Content-Length 帧读写，选型正确。
- `Conn` API：`NewConn(ctx, stream, h Handler, opts...) *Conn`（conn.go:51），
  `Call(ctx, method, params, result, opts...) error`（conn.go:89），
  `Notify(ctx, method, params, opts...) error`（conn.go:140），
  `DispatchCall(...)(Waiter, error)` + `Waiter.Wait(ctx, result) error`（conn.go:111/361），
  `DisconnectNotify() <-chan struct{}`（conn.go:99），`Close() error`（conn.go:81）。
- `Handler` 接口（`jsonrpc2.go`）：`Handle(context.Context, *Conn, *Request)`——
  官方明确警告：handler 执行期间连接不处理其它请求/响应，**等待响应的 handler 必须异步**；
  提供 `AsyncHandler(h)` 包装（`async.go`）。
- `Waiter.Wait` 用 `select` 等 `ctx.Done()` 或 `call.done`——**取消语义正确**，
  可用于 debounce 请求的取消。
- go.mod：`go 1.12`，`require github.com/gorilla/websocket v1.5.3`（N13 确认）。
- `Request.SetParams(params)` 存在；`params == nil` 时 JSON 中省略 params 字段
  （conn.go:114 注释）——LSP 初始化等无参请求要注意。

### MyGo v0.10.0
- `Window.Update(fn)`（content.go:190）实现为 `postMain(func(){ fn(); w.contentChanged() })`——
  在主线程执行 fn 并请求一帧，线程语义正确（v4 的用法成立）。
- `State.ShowCompletions`（state.go:486）/`ShowHover`（state.go:494）无锁，
  主线程调用正确。

---

## 二、新发现（必须修）

### N17（P0）`VSCodeObjectCodec.ReadObject` 对 Content-Type 头的处理
**证据**：`stream.go` 的 `ReadObject` 按 `\r\n` 读行，遇到单独 `\r` 结束头部；
只认 `Content-Length: ` 前缀，其它头（如 `Content-Type: application/vscode-jsonrpc; charset=utf-8`）
被**忽略**（不报错）。这对 gopls 够用（gopls 通常只发 Content-Length），可接受的已知限制，
但**必须在文档里写明**，且 spike 时用 gopls 真实输出验证。
**修订**：M2 spike 增加「用本机 gopls 实际跑一次 initialize 收发」的验证项，而非只用 mock。

### N18（P0）Handler 阻塞语义要求我们必须用 `AsyncHandler` 或异步 handler
**证据**：`jsonrpc2.go` 的 Handler 文档明确："While it is running, the connection does not
process any other requests or responses. A handler that waits for a call's response must
therefore run asynchronously."
LSP 客户端要处理服务端主动发来的请求（如 `workspace/configuration`、`client/registerCapability`
—— gopls 会发），若 handler 里同步回 `Call` 会**死锁**。
**修订**：M2-1 明确：`NewConn(..., jsonrpc2.AsyncHandler(h), ...)`，
且 handler 内对需要回 Call 的通知（configuration/registerCapability）用独立 goroutine。

### N19（P0）`Call` 的 ctx 取消与 debounce 的代际号是两套机制，需统一
**证据**：`Waiter.Wait` 支持 ctx 取消（conn.go:361），但 `Conn.Call`（conn.go:89）内部也有
`select { case <-ctx.Done(): ... }`。v4 说「过期请求用代际号丢弃」——若只丢弃结果而不取消
在途的 `Call`，请求仍占用服务端资源与连接缓冲区；且 `Call` 的 ctx 若用长生命周期 context，
取消不会生效。
**修订**：M3-1 明确每个请求用 `context.WithCancel`，debounce 新请求时
`cancel()` 上一个 + 递增代际号；双重保险（取消 + 代际丢弃）。

### N20（P1）`go-lsp` 消息结构与 `jsonrpc2.RawMessage` 的兼容
**证据**：`go-lsp`（`sourcegraph/go-lsp`）只定义结构体，其 `CompletionItem` 等字段较旧
（如缺少 LSP 3.17 的 `insertTextMode`、`inlineCompletion`），且它的 `Hover.MarshalJSON`
自定义处理 markedString。若直接把 `go-lsp` 的结构体传给 `Conn.Call` 的 `result` 参数，
JSON 字段名大部分匹配，但**响应里的新字段会被丢弃**——对本次功能（补全/悬浮/诊断/定义）
足够，但要写进限制。
**修订**：M2-2 明确「本次用精简自定义结构体覆盖所需字段，不依赖 go-lsp 的 3.17 完整覆盖」；
`go-lsp` 仅作参考，不引入依赖（反而减少一个依赖，与 N13 的 websocket 一起考虑）。

### N21（P1）简化机会：`jsonrpc2` 的 `Waiter` 可用于 cancel，无需手写代际号
`DispatchCall` + `Waiter.Wait` 原生支持 ctx 取消（conn.go:111/361），
可替代 v4 设想的「代际号 + cancel」中的 cancel 部分。但代际号仍需保留用于
「结果已返回但 UI 已切换」的校验（context 取消不会让已返回的 Wait 变无效）。
**修订**：M3-1 改为「DispatchCall + Wait（ctx 可取消）+ 代际号校验」组合。

---

## 三、对 v4 其余部分的复核（维持）

| v4 章节 | 复核 |
| --- | --- |
| 全局基础 A（path key / EqualFold） | 成立 |
| 全局基础 B（revealLocation，N10/N11/N1/N2） | 维持，第一轮机制核实未变 |
| 全局基础 C（复用现有快捷键派发） | 成立，已核实 `handleAppShortcuts`/`handleEditorShortcut` |
| 全局基础 D（版本/State） | 成立，Show* 方法无锁且主线程调用正确 |
| 全局基础 E（进程/N5/N4） | 成立 |
| 全局基础 F（walk.go/N15） | 成立 |
| M1 工作区搜索 | 成立 |
| M2 客户端 | 修 N17/N18/N19/N20 后成立 |
| M3 接线 | 修 N19/N21 后成立 |
| M4/M5/M6 | 成立 |

## 四、修订动作（v5）

1. M2 spike：增加「gopls 真实 initialize 收发」验证，确认 Content-Length 解析（N17）。
2. M2-1：`NewConn(..., jsonrpc2.AsyncHandler(h))`，并说明 configuration 等通知异步回 Call（N18）。
3. M2-2：不引入 `go-lsp` 依赖，用精简自定义消息结构（N20）。
4. M3-1：`DispatchCall + Waiter.Wait(ctx)` 配合 `context.WithCancel` + 代际号双重校验（N19/N21）。
5. 文档限制补：`VSCodeObjectCodec` 忽略 Content-Type 头、go-lsp 字段覆盖不完整（若仍引入）。
6. 其余维持 v4。
