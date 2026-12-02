# 粘贴图片

状态：**待签收**（未发布）

## 背景

Markdown 写作经常要贴截图。此前在 ZPad 里粘贴截图没有任何反应：剪贴板里是位图、没有文本，编辑器没有东西可插。这个功能把粘贴的图片先存到本机（默认），或上传到 ImgURL，再在光标处插入 Markdown 图片链接。

默认是**本地、离线**：不开图床就不会有任何图片离开电脑。要图床需要在「图片与上传」里显式切换并填写 Token。

## 范围

- 只对 Markdown 文档生效：`.md` / `.markdown` / `.mkd`，或未保存文档在状态栏把语言选为 Markdown。
- 两种来源都支持：
  - 剪贴板位图：截图、网页里「复制图片」；
  - 剪贴板的图片文件：在 Finder / 资源管理器里复制一个 `a.png`。
- 一次只处理一张；剪贴板里有多张图片文件时只取第一张并提示。
- 接受格式：`png` / `jpg` / `jpeg` / `gif` / `webp` / `bmp`。SVG 明确不支持，已有文档里的 SVG 预览不受影响。
- 单张上限 10 MB，本地与 ImgURL 一致。超过时提示，不写入、不上传。
- 文本优先：剪贴板同时有文本和图片时，按普通文本粘贴。
- 有文本、非 Markdown、只读文档、预览模式：一律不拦截。

## 交互

判定顺序：

1. 文档不是 Markdown → 普通粘贴。
2. 剪贴板有文本 → 普通粘贴。
3. 剪贴板有图片文件 → 读原文件（保留原始编码与质量）。
4. 剪贴板有图片文件但不支持（`svg`、`heic` 等）→ 提示「不支持该图片格式」，不插入。
5. 剪贴板有位图 → 用 MyGo 转好的 PNG。
6. 都没有 → 普通粘贴。

粘贴后先在光标处插入占位注释 `<!-- zpad-image:<随机> -->`，保存/上传完成后再替换成 `![](链接)`。结果比这一帧先到时不插注释，直接写链接，避免闪一下。

- 写入或上传失败：删掉占位符，用 toast 说明原因。
- 上传中状态栏的图片按钮旁显示「上传中…」。
- 多光标粘贴时每个光标各插一个占位符，完成后一次性替换成同一链接。

入口：

- 状态栏图标按钮，只在 Markdown 标签出现，紧挨预览按钮，tooltip 为「图片与上传…」。
- 菜单「视图 → 图片与上传…」，任何文档都可用。
- 功能关闭时粘贴图片，每次运行给一次提示，指向配置入口。

默认开启：本地模式 + ZPad 图片目录，开箱即用且不联网。首次本地保存后会一次性说明图片落在哪、在哪里改目录（`imageNoticeShown` 持久化，只提示一次）。

## 设置窗口

「图片与上传」是独立对话框，入口是状态栏（仅 Markdown）和「视图」菜单；设置窗口里不再放图片选项。

- 每项一行标题 + 控件左右对齐，说明文字换行铺满卡片宽度；不再让说明挤在控件旁边的窄列里。
- 「存储方式」用分段控件（本地文件 / ImgURL 图床），二选一一次点击；其余仍用下拉，和主设置窗口一致。
- Token 与「验证」合并成一行（输入框 + 验证按钮），状态显示在下方说明里：验证中为次要色，成功为绿色，失败为红色。
- ImgURL 模式下依次是 Token、相册、压缩图片，底部一行说明去哪拿 Token，其中「ImgURL 图床」是跳官网的链接；本地模式是目录、文件夹（自定义时）、插入的链接预览、打开图片目录。
- 窄窗口（< 400 DIP）时，240 宽的控件（分段、下拉、Token 行）换到标题下一行右对齐；开关和按钮始终和标题同一行。
- 对话框高度随内容；窗口太矮时卡片在对话框内滚动，底部的关闭按钮不会被内容盖住。

## 图片落点与链接

| 模式 | 落点 | 插入的链接 |
| --- | --- | --- |
| ZPad 图片目录（默认） | `<用户数据目录>/images/…` | 绝对路径，如 `![](/Users/…/Application%20Support/ZPad/images/…)` |
| 文档目录 | `<文档所在目录>/images/…` | 相对路径，如 `![](images/…)` |
| 自定义目录 | 用户选择的目录 | 绝对路径 |
| 文档目录 + 未保存文档 | 回落到 ZPad 图片目录 | 绝对路径 |

- 用户数据目录来自 `mygo.App.Path(mygo.PathUserData)`：macOS 是 `~/Library/Application Support/ZPad`，Windows 是 `%AppData%\ZPad`，Linux 是 `~/.config/ZPad`。
- 文件名 `20261201-153012-a1b2.png`：时间 + 4 位随机；写前查重，撞名换一个。
- 目录 `0755`，文件 `0644`，走 `internal/atomicfile`。
- 链接里的空格、`(`、`)`、`<`、`>`、`#`、`?`、`%`、`\` 统一百分号转义。预览读取前会 `PathUnescape`，所以本地图片能正常显示。
- 切换目录不回改历史链接；撤销只撤销链接文本，磁盘文件保留。

## ImgURL

接口固定官方 `https://www.imgurl.org`，不支持自定义地址。

- 上传：`POST /api/v3/upload`，`Authorization: Bearer sk-xxx`，`multipart/form-data`，`file` + 可选 `params`（`album_id`，0 为默认相册；`compress`，服务端压缩）。
- 验证 Token：`GET /api/v3/album_list`，成功时顺带填充相册下拉，不需要先上传一张图。
- 失败按 `msg` 映射：`invalid.token`、`no.sub`、配额类、`upload.too.frequent`（429）、超限、格式错误，未知原因原样展示。
- 压缩是**服务端**行为：开启后 ImgURL 先压缩再存储，节省图床空间和外链体积；上传流量不变，也不改变 10 MB 预检，画质会略有下降。默认关闭，只在 ImgURL 模式显示。
- 请求超时：上传 60 秒，相册列表 15 秒；响应最多读 1 MB。
- Token 明文保存在 `settings.json`（文件权限 0600），UI 用密码框只显示掩码，不写日志、不进错误提示、不进使用统计。
- 「恢复默认设置」保留整个图片配置（含 Token），因为它算用户的外部服务设置，不算偏好。

## 配置

```json
{
  "imagePaste": true,
  "imageStore": "local",
  "imageDirMode": "app",
  "imageDir": "",
  "imageToken": "",
  "imageAlbumID": 0,
  "imageCompress": false,
  "imageNoticeShown": false
}
```

- `imageStore`：`local` | `imgurl`。
- `imageDirMode`：`app` | `document` | `custom`；`custom` 没有目录时回落到 `app`。
- `imageCompress`：ImgURL 服务端压缩，默认关闭。
- 旧设置文件缺字段时按默认值处理。

## 实现位置

- `internal/images`：目录选择、文件名、原子写入、Markdown 链接与百分号转义，纯逻辑 + 表驱动测试。
- `internal/imgurl`：V3 上传与相册列表、multipart、响应与错误映射、超时透传，用 `httptest` 测试。
- `internal/app/imagepaste.go`：粘贴判定、占位符、异步保存/上传、结果回主线程、错误文案、一次性提示。
- `internal/app/image_ui.go`：独立对话框（开关、分段式存储方式、目录、链接预览、Token 与验证、相册、压缩、带官网链接的 Token 说明）、状态栏按钮、选择目录与打开目录；行布局为标题 + 控件一行、说明整行在下方，窄窗口自动换行，高度随内容、短窗口内滚动。
- `internal/app/shortcut.go`：`editorInput` 里先处理图片粘贴。
- `internal/app/view.go`：每帧先收结果，再在构建编辑前插入占位符；绘制对话框。
- `internal/app/menu.go`：视图菜单入口。
- `internal/app/settings_ui.go`：恢复默认时保留图片配置。
- `internal/app/icons.go`：图片图标。
- `internal/settings/settings.go`：字段、默认值与兜底。
- `locales/*.json`：中英文案，已重新 `go tool mygo generate`。

### 为什么不用 `OnPaste`

MyGo v0.10.0 的 `ui.Element.OnPaste` 只对 `ui.TextInput` / `ui.TextArea` 生效（要求元素带 `flagEditable`），代码编辑器 `editor.View` 是自定义文本输入，挂上去不会触发。因此改用编辑器已有的 `editor.State.OnInput`：它在编辑器处理每个输入事件之前调用，能看到：

- macOS 原生菜单 Edit → Paste 送来的 `ui.InputCommand{Text: "paste"}` / `"pasteAndMatchStyle"`；
- 其他平台上先到的 `ui.InputKeyDown`，即 `Cmd+V`（Windows / Linux 为 `Ctrl+V`）。

返回 `true` 表示这次粘贴被接管，编辑器不会再插入空文本。文本粘贴返回 `false`，交给编辑器原本的行为。

## 已知限制

- 编辑器自带右键菜单的「粘贴」直接执行编辑器命令，不经过 `OnInput`，因此图片粘贴请用 `⌘V` / `Ctrl+V`。
- Vim 普通模式的 `p` 读寄存器/纯文本剪贴板，不会上传图片；`⌘V` / `Ctrl+V` 可以。
- 占位符插入和替换是两步撤销。
- 默认的 ZPad 目录会写出绝对路径；分享、换机或发布前需要改成「文档目录」。
- 上传失败不自动重试；重新粘贴一次即可。
- 已有的图片文件不会因切换模式或关闭功能被删除或移动。

## 测试

- `internal/images`：三种目录、未保存回落、路径转义（空格、括号、`#`、`%`、反斜杠）、文件名、保存内容与相对链接。
- `internal/imgurl`：multipart 字段与鉴权、相册参数、压缩参数、成功解析、`invalid.token`、429、HTML 错误页、缺 URL、相册列表、超时。
- `internal/app`：默认本地保存、文档目录相对链接、未保存回落、文本优先、非 Markdown、关闭开关的一次性提示、ImgURL 上传（含压缩参数）、缺 Token、占位符到链接、失败还原、10 MB 上限、菜单命令路径（`Command("paste")`）、状态栏按钮仅 Markdown、对话框文案、分段控件切换存储方式、压缩行只在 ImgURL 出现并可开关、相册行、Token 验证成功与失败、错误文案映射、菜单入口，以及带空格的绝对链接能被预览重新读回。
- `go test ./...`、`go vet ./...`、`go build ./...` 通过。

## 验收清单

- [ ] 默认设置下，Markdown 里 `⌘V` 粘贴截图：出现 `![](…)`，文件在 ZPad 数据目录 `images/` 下，预览能显示。
- [ ] 目录切到「文档目录」：链接是 `images/…` 相对路径；未保存文档仍回落到 ZPad 目录。
- [ ] 自定义目录：可选择、可打开；链接为绝对路径。
- [ ] Finder 复制 `a.png` 后粘贴：上传或拷贝的是原文件。
- [ ] 剪贴板同时有文字和图片：插入文字。
- [ ] 非 Markdown 文档粘贴图片：无变化。
- [ ] 关闭开关后粘贴图片：buffer 不变，出现一次提示。
- [ ] ImgURL：填 Token → 验证成功并出现相册；粘贴后插入 `https://…` 链接，本地不落文件。
- [ ] 打开「压缩图片」后粘贴，ImgURL 返回的是压缩后的图片；关闭后恢复原图，10 MB 预检不变。
- [ ] 对话框在宽窗口下标题与控件同一行、说明整行铺满；窄窗口下宽控件换行；窗口很矮时内容可滚动，关闭按钮始终可见。
- [ ] Token 错误、额度用尽、429、超过 10 MB、SVG：都有对应提示。
- [ ] 状态栏图片按钮只在 Markdown 显示；「视图 → 图片与上传…」随时可进。
- [ ] 上传中状态栏显示「上传中…」；成功后占位符消失。
- [ ] 「恢复默认设置」后 Token、目录、开关保持不变。
- [ ] macOS 菜单粘贴、Windows / Linux `Ctrl+V`、Vim 插入模式各验一次。
