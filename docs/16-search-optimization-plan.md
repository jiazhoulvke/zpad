# 搜索算法优化开发方案（优先 1 + 5）

本文是针对 `internal/app/search.go` 调研结果（`docs/16-search-research.md` 的结论，
见对话记录）的实施计划。目标：在不改变搜索语义与结果顺序的前提下，提升大工作区
搜索的吞吐与响应性。本次只实现：**1. 多文件并行扫描**、**5. 正则路径可取消**。

## 目标与非目标

### 目标
- 工作区文件数较多时，扫描吞吐显著提升（利用多核）。
- 正则搜索在超大文件上也能被新查询及时取消，不阻塞 UI。
- 结果顺序、上限、去重、错误行为与当前实现完全一致。

### 非目标（本次不做）
- 2：整篇 UTF-8 物化的分块替代（收益中等、复杂度高，留给后续量化后再定）。
- 4：Unicode 大小写路径的 ASCII 前缀跳步（收益依查询而定，后续量化）。
- 3：`plainMatches` 的密集匹配优化（当前稀疏场景已足够）。

## 现状关键事实（已核实代码）

- `scanDocuments`（search.go:459）对 `inputs` **串行**循环，每个输入调用 `cs.scan` /
  `cs.scanSnapshot`，顺序 append 结果行。调用点：`startSearch` 的 goroutine
  （search.go:817）、基准测试（mem_bench_test.go:472/694/713）、单测（search_test.go:254/283）。
- `scanDocuments` 的语义：
  - 每文件上限 `searchMaxPerFile`，全局上限 `searchMaxTotal`；截断时 `truncated=true`。
  - 达到全局上限后不再处理后续输入（但会把 `truncated` 置真）。
  - 结果按输入顺序分组（header + hits）；顺序必须稳定，不能按完成顺序。
  - `cancel` 关闭后返回已收集的结果，不再继续。
- 正则路径：`cs.scan` 使用 `re.FindAllStringIndex(text, limit)`（search.go:182），
  **一次性跑完整个文件**，期间不检查 `cancel`。这是响应性缺口。
- 非正则路径：`scanSnapshot` 每 64 个 chunk 检查一次 cancel（search.go:225），已可取消。
- 测试：`TestScanDocumentsCapsMatches`、`TestScanDocumentsStopsWhenCancelled`、
  `TestSearchScansEachOpenDocumentOnce`、`TestSearchGroupsByDocument` 以及基准
  `BenchmarkMemSearch10MBASCIIFold` / `BenchmarkMemSearch20DocsUnicode` 覆盖当前行为。

## 实现步骤

### M1 — 正则路径可取消（先做，风险最低）

改动文件：`internal/app/search.go`、新增单测。

1. 给 `compiledSearch` 的扫描入口增加 cancel 感知的变体：
   ```go
   func (cs *compiledSearch) scanCancel(text string, limit int, cancel <-chan struct{}) (matches []textMatch, cancelled bool)
   ```
   - 仅当 `cs.re != nil` 时走新逻辑；其它分支复用 `cs.scan`。
   - 用 `re.FindStringIndex(text[from:])` 循环代替 `FindAllStringIndex`：
     每找到一次匹配追加（含 `wholeWordAt` 过滤），`from = 匹配末尾`；
     每处理 N 个匹配（如 64）或每扫描约 64KB 检查一次 `cancel`。
   - 取消时返回已找到的 matches 与 `cancelled=true`。
   - 保持与 `FindAllStringIndex` 相同的语义：不重叠、跳过空匹配、应用 `wholeWord`。
2. `scanDocuments` 中：
   - 打开文档且 `!cs.lineSafe` → `cs.scanCancel(in.snap.String(), remaining+1, cancel)`；
   - 磁盘输入（`in.doc == nil`）→ 同样 `scanCancel(in.text, ...)`；
   - 返回 `cancelled` 时立即返回当前已收集结果。
3. `scanText`（纯函数测试用）保持原签名不变，内部仍调 `cs.scan`，避免影响现有测试与基准。
4. 测试：
   - `TestScanCancelRegexLargeText`：大文本 + 正则 + 已关闭的 cancel → 零结果、快速返回。
   - `TestScanCancelRegexKeepsSemantics`：同样输入用 `scanText` 与 `scanCancel(nil)`，结果逐项相等（覆盖普通、wholeWord、空匹配跳过）。
   - `TestScanDocumentsStopsWhenCancelled` 增加正则查询变体，确认取消时零结果。

验收：正则路径可在取消后及时退出；结果语义与非取消路径完全一致；现有测试与基准通过。

### M2 — 多文件并行扫描

改动文件：`internal/app/search.go`、新增单测、基准。

1. 把每个输入扫成一个独立结果：
   ```go
   type inputResult struct {
       index    int
       matches  []textMatch
       files    int
       truncated bool
       err      error
       cancelled bool
   }
   ```
   - 抽出 `scanInput(cs, in, remaining, cancel) inputResult`，封装当前循环体里的
     “选 scan / scanSnapshot / hitOf” 之外的纯匹配部分（hitOf 用于生成 rows，放到汇总阶段）。
   - 注意 `carry` 是跨输入的优化（复用缓冲），并行后每个输入独立持有，收益损失很小，
     改为每个 worker 自己 `var carry []byte`。
2. 并行调度：
   - 用 `runtime.GOMAXPROCS(0)` 限制 worker 数，最多 8，最少 1；
     输入数 < 2 时直接串行，避免 goroutine 开销。
   - 用 `sync.WaitGroup` + 带缓冲的 results channel（容量 `len(inputs)`），
     每个 worker 处理一个输入；worker 从 `atomic` 计数器领任务，或简单按索引分片。
   - **上限语义**：并行会同时扫描多个输入，可能超过 `searchMaxTotal`。汇总阶段按
     `index` 顺序取每个输入的结果，逐个累加到 `total`；一旦 `total >= searchMaxTotal`，
     不再添加该输入及之后输入的命中，并置 `truncated=true`。这样结果与串行实现一致
     （顺序、上限、截断标志都相同），只是提前做了一些无用扫描——可接受。
   - 取消：worker 开始前与扫描中检查 `cancel`（M1 已让正则可取消）；汇总阶段也检查，
     立即返回已收集结果。
3. 汇总阶段按 `index` 排序（channel 收集后 `sort.Slice`）再生成 `rows`：
   - 每个输入：header + hits，`hitOf`（`makeHit` / `makeTextHit`）在此阶段调用，
     使用 `in.snap` / `in.text`。
4. 测试：
   - `TestScanDocumentsParallelMatchesSerial`：构造 20 个输入（含重复文件名、不同内容），
     分别用并行实现与“强制串行的参考实现”比较 rows/files/truncated 完全一致。
     为便于测试，把并行调度封装为 `scanDocumentsWith(workers int, ...)`，
     `workers=1` 即串行参考；对外 `scanDocuments` 用默认 worker 数。
   - `TestScanDocumentsParallelCancel`：并行扫描中关闭 cancel，确认快速返回且无 goroutine 泄漏
     （用 `runtime.NumGoroutine` 粗略检查，或用 `-race` + waitgroup）。
   - 保留 `TestScanDocumentsCapsMatches` / `TestScanDocumentsStopsWhenCancelled` 不改动。
5. 基准：
   - 新增 `BenchmarkMemSearchManyFiles`：几十个小文件 vs 当前串行，对比 ns/op。
   - 现有 `BenchmarkMemSearch10MBASCIIFold`（单输入）预期不变（走串行快路径）。

验收：多文件场景吞吐提升；结果与串行实现逐项一致；`-race` 无警告；现有测试通过。

## 风险与对策

| 风险 | 对策 |
| --- | --- |
| 并行改变结果顺序 | 汇总按 `index` 排序；上限语义在汇总阶段按原顺序累加 |
| 并行提前扫描造成额外 CPU | 每文件上限仍生效；worker 数封顶 8；输入 < 2 走串行 |
| 并行下 cancel 不生效 | worker 与汇总阶段均检查；M1 已让正则可取消 |
| `editor.Snapshot` 跨 goroutine 使用 | `Buffer.Snapshot()` 本身线程安全（代码注释明确），只读；每个 worker 用自己那份 |
| `carry` 复用丢失 | 改为每 worker 独立 `var carry []byte`，语义不变，性能影响很小 |
| 基准波动 | 用 `benchtime` 多次运行取稳定值；单输入基准作为对照 |

## 关键文件清单

| 文件 | 改动 |
| --- | --- |
| `internal/app/search.go` | `scanCancel`、并行调度、汇总逻辑 |
| `internal/app/search_test.go` | 语义等价、取消、上限、并行/串行一致性测试 |
| `internal/app/mem_bench_test.go` | 多文件并行基准 |

## 实施顺序

1. M1：正则可取消 + 测试（可独立提交、独立验证）
2. M2：并行扫描 + 一致性测试 + 基准（在 M1 之上提交）
3. 全量验证：`go test ./...`、`go vet ./...`、`go test -race ./internal/app`、基准对比

两步都完成后，再评估是否值得做非目标里的 2 / 4。
