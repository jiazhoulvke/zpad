# 搜索算法优化开发方案

本文是针对 `internal/app/search.go` 调研结果的实施计划。目标：在不改变搜索语义与
结果顺序的前提下，提升大工作区搜索的吞吐与响应性。

## 里程碑与状态

| 里程碑 | 内容 | 状态 |
| --- | --- | --- |
| M1 | 正则路径可取消 | 已完成（`dc3aff3` + `63f760f`）|
| M3 | 伪正则字面量快速路径 | 已完成（`0a88116`）|
| M2 | 多文件并行扫描 | 已完成（本次提交）|

## 目标与非目标

### 目标
- 正则搜索在超大文件上能被新查询及时取消，不阻塞 UI。（M1）
- 伪正则查询享受字面量 SIMD 跳步，吞吐提升一个数量级。（M3）
- 工作区文件数较多时，利用多核提升吞吐。（M2）
- 结果顺序、上限、去重、错误行为与当前实现完全一致。

### 非目标
- 整篇 UTF-8 物化的分块替代（收益中等、复杂度高，量化后再定）。
- Unicode 大小写路径的 ASCII 前缀跳步（M3 已覆盖最常见的纯 ASCII 场景）。
- `plainMatches` 的密集匹配优化（当前稀疏场景已足够）。

## M1 实测结论（重要）

M1 只解决"可取消"，**不提升吞吐**：同一 `(?m)(?i)` 正则扫 9MB，优化前后均约 195ms
（噪声范围内）。实测暴露了更大的机会：正则模式下做不区分大小写的纯 ASCII 查询
走 `(?i)` Unicode 自动机约 195ms，而字面量模式 `indexFoldASCII` 仅约 5ms，
**相差 40 倍**。这是 M3 要解决的。

## 现状关键事实（已核实代码）

- `scanDocuments`（search.go:505）对 `inputs` **串行**循环，顺序 append 结果行。
  调用点：`startSearch` 的 goroutine（search.go:817）、基准测试、单测。
- `scanDocuments` 语义：每文件上限 `searchMaxPerFile`，全局上限 `searchMaxTotal`；
  达到全局上限后不再处理后续输入（置 `truncated=true`）；结果按输入顺序分组；
  `cancel` 关闭后返回已收集结果。
- 正则路径：`cs.scan` 用 `re.FindAllStringIndex(text, limit)`（search.go:182）。
- 非正则路径：`scanSnapshot` 每 64 个 chunk 检查 cancel（search.go:225），已可取消。
- `regexp.QuoteMeta` 的元字符集合（Go 源码已核实）：`\.+*?()|[]{}^$`。

---

## M1 — 正则路径可取消（已完成）

1. `compiledSearch.scanCancel(text, limit, cancel)`：用 `FindAllStringIndex` 收集匹配，
   调用前检查 cancel，每 64 个匹配再检查；取消返回已收集结果与 `cancelled=true`。
2. `scanDocuments` 的正则路径（打开文档、磁盘输入）改走 `scanCancel`。
3. `scanText` 保持原签名与语义。
4. 测试：语义等价、大文本快速取消、`scanDocuments` 正则取消，均通过。
5. 实测：吞吐与原实现 parity（~195ms/9MB）；收益在响应性，不在速度。

---

## M3 — 伪正则字面量快速路径（待做，优先级最高）

**问题**：用户勾选"正则"后，输入不含任何正则元字符的查询（如 `TARGETMARKER`、
`needle`），`compileSearch` 仍构造 `(?m)(?i)query`。Go RE2 的 `(?i)` 启用 Unicode
大小写折叠，对 9MB 文本约 195ms；普通模式 `indexFoldASCII` 约 5ms。

**思路**：regex 模式下若查询是"伪正则"（不含元字符），走字面量路径而非 RE2 自动机。

改动文件：`internal/app/search.go`、新增单测与基准。

1. 在 `compileSearch` 的 `opt.regex` 分支开头加判断：
   ```go
   func isRegexMetaFree(q string) bool {
       for i := 0; i < len(q); i++ {
           switch q[i] {
           case '\\', '.', '+', '*', '?', '(', ')', '|', '[', ']', '{', '}', '^', '$':
               return false
           }
       }
       return true
   }
   ```
   元字符集合与 `regexp.QuoteMeta` 完全一致。
2. 若 `isRegexMetaFree(query)` 为真：
   - 区分大小写 → `cs.needle = query`，`cs.re = nil`；
   - ASCII 且不区分大小写 → `cs.needle = asciiLower(query)`，`cs.asciiFold = true`，`cs.re = nil`；
   - 非 ASCII → 保留 RE2，用 `regexp.MustCompile("(?i)" + regexp.QuoteMeta(query))`；
   - `cs.lineSafe = !strings.ContainsRune(query, '\n')`，维持与原行为一致。
3. 保留 `cs.query` 与 `opt.regex` 原值，仅改变底层扫描实现——对调用方透明。
4. 语义核对：
   - `wholeWord` 由 `plainMatches` 统一处理，与正则路径的 `wholeWordAt` 一致；
   - 不区分大小写的 ASCII 用 `indexFoldASCII`，与 `(?i)` 在 ASCII 范围等价；
   - 非 ASCII 仍走 RE2，语义不变。
5. 测试：
   - `TestPseudoRegexUsesLiteralPath`：`regex:true` 的 `TARGETMARKER` 断言
     `cs.re == nil && cs.asciiFold`，结果与 `regex:false` 逐项一致。
   - `TestPseudoRegexWithMetaStaysRegex`：含元字符时仍 `cs.re != nil`。
   - `TestPseudoRegexUnicodeFallback`：非 ASCII 伪正则正确匹配大小写变体。
6. 基准：
   - `BenchmarkPseudoRegexFastPath`：9MB、`regex:true` 纯 ASCII 查询，
     目标从 ~195ms 降到 ~5ms。

验收：伪正则走字面量快路径，结果与原正则模式逐项一致；含元字符的正则不受影响；
基准提升一个数量级以上。

---

## M2 — 多文件并行扫描（已完成）

1. 抽出 `scanInput(cs, in, remaining, cancel) inputResult`，封装纯匹配部分。
2. 并行调度：worker 数 `min(GOMAXPROCS, 8)`，输入 < 2 走串行。
3. **关键**：汇总阶段按输入 `index` 排序、按原顺序累加到全局上限——保证结果顺序、
   file 数、截断标志与串行实现完全一致。
4. `carry` 改为每 worker 独立。
5. 测试：`scanDocumentsWith(workers int, ...)`，`workers=1` 作串行参考做一致性对比；
   取消测试；`-race` 无警告。
6. 基准：`BenchmarkMemSearchManyFiles`。

验收：多文件吞吐提升；结果与串行逐项一致；无数据竞争。

---

## 风险与对策

| 风险 | 对策 |
| --- | --- |
| 伪正则改变语义 | 元字符集合与 `QuoteMeta` 一致；ASCII 折叠等价；非 ASCII 仍走 RE2；逐项对比测试 |
| 并行改变结果顺序 | 汇总按 `index` 排序；上限按原顺序累加 |
| 并行做无用功 | 每文件上限仍生效；worker 封顶 8；少输入走串行 |
| 并行下 cancel 不生效 | worker 与汇总均检查；M1 已让正则可取消 |
| `editor.Snapshot` 跨 goroutine | `Buffer.Snapshot()` 只读且线程安全；每 worker 独立持有 |
| 基准波动 | 多次运行取稳定值；单输入基准作对照 |

## 关键文件清单

| 文件 | 改动 |
| --- | --- |
| `internal/app/search.go` | `scanCancel`（已完成）、伪正则快路径、并行调度与汇总 |
| `internal/app/search_test.go` | 语义等价、取消、上限、并行/串行一致性、伪正则测试 |
| `internal/app/mem_bench_test.go` | 多文件并行基准、伪正则快路径基准 |

## 实施顺序

1. ~~M1：正则可取消~~（已完成）
2. ~~M3：伪正则字面量快速路径~~（已完成，~37×）
3. ~~M2：多文件并行扫描~~（已完成，~4.6×）
4. 全量验证：`go test ./...`、`go vet ./...`、`go test -race ./internal/app`、基准对比

### 实测总览

| 优化 | 场景 | 优化前 | 优化后 | 倍率 |
| --- | --- | --- | --- | --- |
| M3 | 正则模式纯 ASCII 查询 9MB | 195ms | 5.3ms | ~37× |
| M2 | 80 个大文件工作区扫描 | 18.9ms | 4.1ms | ~4.6× |
| M1 | 正则扫描响应性 | 无法取消 | 及时取消 | — |
