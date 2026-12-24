# x_chat · α_3

[X_WORK](https://github.com/Bowen-Xue-ac2/x_work) · 06 / WeChat · Windows

在终端搜索联系人和已同步的聊天记录，查看未读，进入一个对话收发消息。使用手机授权的独立微信会话，运行时不需要桌面微信、WeFlow、OCR 或额外的命令行进程。

**发送行为已变更。** 在对话里输入 `send 正文` 或 `reply 03 正文` 后，回车就会发送。管道命令也默认发送一次。旧脚本如果只想预览，请在运行前加上 `--dry-run`。超时后请先核对回显，客户端不会自动重发。

## 开始使用

安装后可以运行 `x_chat`、`x_work chat` 或 `x_work 6`。首次运行请用手机扫码，核对设备并确认。这是非官方客户端，电脑模式可能让已登录的另一台电脑退出，平板模式也可能替换已有平板会话。

```powershell
x_chat login --window
x_chat
```

- `x_chat login --tablet --window` 使用单独的平板目录。两种设备都已登录时，请显式传入 `--desktop` 或 `--tablet`。
- `x_chat login --renew --window` 重新授权原账号。请先正常退出同一设备的同步会话。
- `x_chat --offline` 和 `x_chat tui --offline` 只浏览已同步记录。不会保存未读变更、发送消息或请求同步。
- `x_chat status` 只显示本机统计。`x_chat sync --summary` 收取并核对本机记录。每个设备同时只允许一个在线读写会话。
- `x_chat --no-color` 或 `NO_COLOR=1` 关闭主题颜色。`x_chat --help` 显示完整命令。

## 搜索和未读

首页只列未读。输入搜索词时可以用 ↑ ↓ 选择结果，回车打开。直接提交搜索词会显示编号列表，匹配到的消息可以定位到原对话上下文。新消息到达后，已显示的编号仍对应原来的联系人或消息。`Ctrl+K` 返回搜索。

| 命令 | 功能 |
| --- | --- |
| `home`、`unread`、`ls` | 返回首页、查看未读或列出常规会话 |
| `contacts 关键词` | 按备注、昵称、别名或账号查找 |
| `find 关键词`、`search --all 关键词` | 搜索联系人和记录。后者包含归档 |
| `open 01`、`cd 01`、`filehelper` | 进入列表项或文件传输助手 |
| `next`、`prev`、`back` | 翻页或返回首页 |
| `archive`、`archive 关键词` | 打开归档或在归档内搜索 |
| `archive 01`、`unarchive 01` | 归档或移回指定会话。在对话里用 `.` 代替编号 |
| `sync`、`watch off`、`watch on` | 立即收取、暂停或恢复自动收取 |
| `tui`、`quit` | 切换到全屏模式或退出 |

默认把 `gh_` 开头的公众号和已知服务账号放进归档。归档不会删除记录、取消关注或改动微信端设置。手动选择优先，归档里的未读仍会保留。首次升级时，沿用旧版全屏会话保存的未读数。没有旧读标记时，以本机已有记录为起点统计之后收到的消息。其他设备的已读位置可能不同。

## 单个对话

| 命令 | 功能 |
| --- | --- |
| `pwd`、`read 20`、`older`、`newer` | 查看会话身份、消息编号或前后页 |
| `search 关键词`、`jump 03` | 在当前会话查找，或定位第 03 条消息引用的原文 |
| `send 正文` | 发送一次 |
| `reply 03 正文` | 用微信原生引用直接回复第 03 条消息 |
| `quote 03`、`cancel` | 选中下一次发送所用的引用，或取消 |
| `send 正文 --dry-run` | 只检查正文与目标，保留引用 |

全屏模式用 `Tab` 切换未读、会话、联系人和归档。`Alt+A` 归档或移回。打开对话后，空输入框下用 ↑ ↓ 选消息，`Ctrl+R` 引用，`Ctrl+X` 取消，`Alt+J` 跳到原文。`Enter` 发送，`Alt+Enter` 换行，`Esc` 返回。`Ctrl+G` 查看快捷键，`Ctrl+Q` 退出。前台显示对话底部时会尝试同步微信已读。

## 管道

通过标准输入传递 UTF-8 正文。以下示例只做检查。

```powershell
'hello' | x_chat send --to filehelper --dry-run
x_chat check --to filehelper
```

去掉 `--dry-run` 就会发送。`--name` 要求唯一精确匹配的个人联系人。`--to` 使用已知账号 ID。`check` 只核对本机的发送回执与独立同步回显，不能证明对方已读。

## 从源码构建

需要 Windows、PowerShell 7、Git 和 Go 1.25 或更新版本。在固定且可写的目录内构建。

```powershell
.\build.ps1 test
.\build.ps1 vet
.\build.ps1 app
.\out\x_chat.exe --version
```

首次构建会拉取 [kevmo314/wechat-cli 的固定版本](https://github.com/kevmo314/wechat-cli/tree/1d57a4017d6896983944cf026be496ec93bc314c) 并校验 Go 模块。构建脚本通过 Go overlay 接入本项目的界面和存储，上游工作树保持只读。本仓库仅发布项目自身的源码、测试、文档和启动脚本。上游依赖不随仓库分发。

可以直接运行 `.\out\x_chat.exe`。如需 X_WORK 集成，将构建结果放到 `%LOCALAPPDATA%\Programs\X_work\x_chat.exe`，把 `windows` 下的两个启动脚本放入 `%LOCALAPPDATA%\Microsoft\WindowsApps`。已有安装请先备份。程序仍从构建目录读取本机记录。

## 数据范围

- 当前 Windows 用户的 DPAPI 保护会话、同步游标、消息批次、草稿、未读位置和归档选择。记录位于构建目录的 `.local/<SID>/<设备>/native/`。不要提交、发布或清理 `.local`。换目录构建会改变数据位置。手动下载的附件是普通本地文件。
- `x_chat db [db_storage目录]` 检查数据库格式。`x_chat local [db_storage目录]` 仅供浏览可直接读取的普通 SQLite 副本，和在线会话分开。增量读取参考 [WeFlow](https://github.com/hq07/WeFlow) 的会话基线与消息去重，以及[公开的数据库格式说明](https://github.com/bojieli/greenbubbles/blob/main/docs/WECHAT_DATABASE_FORMAT.md)。
- 实际可搜索范围取决于本机已同步的记录。没有完整桌面历史保证。暂不提供媒体上传、语音视频通话、支付或完整小程序功能。
