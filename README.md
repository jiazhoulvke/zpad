# ZPad

> **关于本仓库**：这是 [helloxz/zpad](https://github.com/helloxz/zpad) 的 fork，在其基础上增加了 LSP、工作区搜索、导航历史与资源管理器右键菜单等功能。新增功能见下方「与原项目的差异」；其余行为与原项目一致。

ZPad 是一款轻量、原生、纯粹的文本编辑器，基于 [MyGo](https://mygo.run/) 框架进行开发，没有插件、没有云同步、没有 Git、没有 AI、没有 WebView。

## 功能特点

- 支持打开整个项目，文件树随点随开
- 支持常见文本格式：txt、md、css、js、json、yaml、yml、html、conf、toml、go、py、php 等
- 原生渲染，不使用 WebView，启动快、内存占用更低
- 跨平台：支持 macOS、Windows 和 Linux
- 支持左右、上下分屏查看与编辑
- 支持一键在线更新
- 支持 Markdown 原生预览
- Markdown 支持粘贴截图或图片文件并自动插入链接，默认保存在本机，也可切换到 ImgURL 图床
- 支持代码片段：按分组管理，点一下插入到光标处
- 内置 20 套主题：ZPad 亮 / 暗色、One Dark、Dracula、Nord 等，可跟随系统
- 支持中文、英文双语切换
- 内置基础文本工具：查找、替换、大小写转换等
- 工作区搜索：`Ctrl+Shift+F` 搜索整个工作区（含未打开的文件），尊重 `.gitignore`；并行扫描 + 字面量 SIMD 跳步，搜索快
- LSP 支持：可配置任意语言服务器，提供补全、悬浮文档、诊断、跳转定义与引用列表
- 导航历史：`Alt+←/→` 或鼠标侧键在跳转定义 / 引用后返回 / 前进
- Windows 资源管理器右键菜单：一键添加 / 清理「Open in ZPad」

## 与原项目的差异

本 fork 基于 [helloxz/zpad](https://github.com/helloxz/zpad)，在其之上新增：

- **LSP**：手动配置语言服务器（默认关闭），支持补全、悬浮、诊断、跳转定义与引用列表；设置面板可添加 / 修改 / 删除任意数量的语言，状态栏显示运行状态与完整命令行。
- **搜索**：`Ctrl+Shift+F` 扩展到整个工作区（尊重 `.gitignore`，含未保存内容）；保留 `Ctrl+Alt+F` 只搜索已打开的文件。后台并行扫描，输入新查询会取消旧搜索。
- **导航**：`F12` 跳转定义后可用 `Alt+←/→` 或鼠标侧键返回 / 前进；`Shift+F12` 打开引用列表。
- **Windows 右键菜单**：设置里一键添加 / 清理「Open in ZPad」，无需管理员权限，带应用图标。
- **稳健性修复**：日志句柄在退出时正确释放；LSP 服务器以打开的工作区为启动目录；Windows 上启动 LSP 不弹出 cmd 窗口。

原项目的编辑器、分栏、主题、Markdown 预览、片段、文本工具、会话恢复、自动更新等均保持不变。详细实现记录见 [docs/15-lsp.md](./docs/15-lsp.md)、[docs/16-search-optimization-plan.md](./docs/16-search-optimization-plan.md)。

仓库地址：<https://github.com/jiazhoulvke/zpad>（fork）；原项目：<https://github.com/helloxz/zpad>。

## 快捷键

macOS 使用 `⌘`（Command），Windows / Linux 使用 `Ctrl`；`⌃` 表示 macOS 的 Control 键。

### 文件

| 动作 | macOS | Windows / Linux |
| --- | --- | --- |
| 新建文件 | `⌘N` | `Ctrl+N` |
| 打开文件 | `⌘O` | `Ctrl+O` |
| 打开文件夹 | `⌘⇧O` | `Ctrl+Shift+O` |
| 保存 | `⌘S` | `Ctrl+S` |
| 另存为 | `⌘⇧S` | `Ctrl+Shift+S` |
| 关闭当前标签 | `⌘W` | `Ctrl+W` |

### 编辑

| 动作 | macOS | Windows / Linux |
| --- | --- | --- |
| 撤销 / 重做 | `⌘Z` / `⌘⇧Z` | `Ctrl+Z` / `Ctrl+Shift+Z` |
| 查找 | `⌘F` | `Ctrl+F` |
| 替换 | `⌘⌥F` | `Ctrl+H` |
| 下一个 / 上一个匹配 | `⌘G` / `⌘⇧G` | `F3` / `Shift+F3` |
| 跳转到行 | `⌃G` | `Ctrl+G` |
| 切换注释 | `⌘/` | `Ctrl+/` |
| 选择下一个相同文本 | `⌘D` | `Ctrl+D` |
| 选择所有相同文本 | `⌘⇧L` | `Ctrl+Shift+L` |
| 删除当前行 | `⌘⇧K` | `Ctrl+Shift+K` |

大小写转换没有默认快捷键，可在工具栏的 `Aa` 菜单或「编辑 → 大小写转换」中使用。

### 视图

| 动作 | macOS | Windows / Linux |
| --- | --- | --- |
| 切换侧栏 | `⌘B` | `Ctrl+B` |
| 切换分屏 | `⌘\` | `Ctrl+\` |
| 在工作区中搜索 | `⌘⇧F` | `Ctrl+Shift+F` |
| 在已打开文件中搜索 | `⌘⌥F` | `Ctrl+Alt+F` |
| 插入代码片段 | `⌘⇧J` | `Ctrl+Shift+J` |
| 切换 Markdown 预览 | `⌘⇧V` | `Ctrl+Shift+V` |
| 返回源码（Markdown 预览中） | `Esc` | `Esc` |
| 在浏览器中打开 HTML | `⌘⇧B` | `Ctrl+Shift+B` |
| 打开设置 | `⌘,` | `Ctrl+,` |
| 最小化窗口 | `⌘M` | 使用标题栏按钮 |

跨文件搜索面板中，输入后按 `↵` 搜索（结果是最新时直接打开选中项），`↑` / `↓` 选择结果，`Esc` 关闭面板。

搜索支持三种模式：区分大小写、全词匹配、正则。输入框左下角显示当前范围（工作区 / 已打开的文件）。已打开的文件总是搜索缓冲区内容，包含尚未保存的修改；工作区扫描会跳过 `.git`、`node_modules` 和隐藏文件，并遵守 `.gitignore`。搜索在后台并行执行，输入新查询会取消旧搜索，不会卡住界面。

代码片段面板中，`↑` / `↓` 选择、`↵` 插入、`Esc` 关闭；左栏是分组（首行「全部」），右栏是片段，表头的 `＋` 新建分组或片段，`✎` / `🗑` 改名或删除选中的分组。

编辑器保留了 MyGo 内置的完整键位（多光标、行移动、折行、代码折叠等），以上只列出 ZPad 自己定义和常用的部分。

### LSP 与导航

| 动作 | macOS | Windows / Linux |
| --- | --- | --- |
| 跳转定义 | `F12` | `F12` |
| 查找引用 | `⇧F12` | `Shift+F12` |
| 后退 / 前进 | `⌥←` / `⌥→` | `Alt+←` / `Alt+→` |
| 触发补全 | `⌃Space` | `Ctrl+Space` |

后退 / 前进同样绑定鼠标侧键。语言服务器默认关闭，在「设置 → 语言服务器」中添加任意语言及其启动命令（例如 `go` → `gopls`）并启用即可；没有数量限制，服务器以当前工作区为启动目录。状态栏的 `LSP` 按钮可查看运行状态与完整命令行，语言名称后的绿勾 / 红叉表示运行成功 / 失败。详细说明见 [docs/15-lsp.md](./docs/15-lsp.md)。

## 截图

| 亮色 | 暗色 |
| --- | --- |
| ![亮色](./website/assets/screenshots/split.png) | ![暗色](./website/assets/screenshots/split-dark.png) |

| 设置（亮色） | 设置（暗色） |
| --- | --- |
| ![设置亮色](./website/assets/screenshots/settings.png) | ![设置暗色](./website/assets/screenshots/settings-dark.png) |

| Markdown 预览（GitHub Light） | 跨文件搜索（One Dark） |
| --- | --- |
| ![Markdown 预览](./website/assets/screenshots/preview.png) | ![跨文件搜索](./website/assets/screenshots/search-dark.png) |

## 联系

- 博客：<https://blog.xiaoz.org/>
- X：<https://x.com/xiaozblog>
