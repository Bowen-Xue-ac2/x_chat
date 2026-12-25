# x_chat · X_WORK β

在会话中直接输入文字并回车发送。用 `vim` 打开多行编辑器，`:wq` 只保存草稿。输入框中按 Ctrl+S 也可保存。`drafts` 只列出当前账号和会话的草稿。用 `recover ID` 阅读，`vim-draft ID` 另存修改，`send-draft ID` 发送。未确认送达时先核对聊天记录。`vim N` 仍用于阅读微信附件。

[X_WORK](https://github.com/Bowen-Xue-ac2/x_work) · 02 / Chat · Windows

用 `x_chat`、`x_work chat` 或 `x_work 2` 打开统一聊天工作台。`x_chat --demo` 使用内存样例。原来的 `x_slack` 现在转发给同目录的 `x_chat.exe`。

| 工作区 | 直接进入 | 连接 |
| --- | --- | --- |
| `1`、`2` | `x_chat -w 1`、`x_chat -w 2` | 按本机配置的顺序选择 Slack，使用 `x_chat -w 1 login` 或 `x_chat -w 2 login`。登录会核对团队 ID。 |
| `3` | `x_work wechat` | `x_chat pair 3` 检查当前授权，失效时可重新扫码。 |
| `4` | `x_work tg` | `x_chat tg login`，在 Telegram 的设备设置中连接桌面设备。 |
| `5` | `x_work wa` | `x_chat wa login`，在 WhatsApp 的已关联设备中扫码。 |

用 `x_chat pair`、`x_work pair` 或主页 **L** 打开固定登录菜单。可选 1–5，已登录的工作区也会显示。应用内可直接输入 `pair` 或 `pair 3`。首次输入手机号时带上国家码，输入内容隐藏。二维码、二步验证和设备确认只在本机和手机完成。`x_chat tg status`、`x_chat wa status` 核验当前绑定，`x_chat home --summary` 查看各来源统计。`x_chat home --offline --summary` 只检查本机数据。

打开工作台后，微信由一个后台进程负责收取消息。关闭前台后继续同步，断网后自动重连。服务端撤销授权时暂停同步，用 `x_chat pair 3` 在手机上重新确认。`x_chat session status` 查看状态与上次成功时间。`x_chat session stop` 暂停并关闭自动启动，`x_chat session start` 恢复，`x_chat session restart` 重启同步进程。

在聊天命令行输入 `cd` 或 `cd ..` 逐层返回，`cd home` 直接回到 X_WORK。

## 统一工作台

- `home` 展示跨工作区未读与最近收发，`unread` 只看未读。`search 文本` 搜索五个工作区的本机索引。`search --remote 文本` 还会向两个 Slack 工作区发送查询。缺少 `search:read` 时只能从可见会话补读部分历史。
- 输入工作区编号后，使用 `ls`、`dm`、`contacts`、`open 1`、`cd #channel`、`pwd` 和 `back`。同名会话应按列表编号选择。`read 1` 查看消息，`more` 请求更早的记录。`Tab` 补全，Slack 中输入 `@` 后可用方向键选人。
- 在 Telegram 和 WhatsApp 中，`contacts 关键词` 还能找没有对话记录的联系人。Telegram 读取当前账号的通讯录并在本机筛选。WhatsApp 查询已同步的联系人。使用 `open 01` 核对会话再输入正文。离线时只查已缓存会话。
- `reply 1 正文 --dry-run` 只预览，并清除这一次引用。下一条普通消息发到当前会话。
- **进入会话后，输入正文再按 Enter 就会发送。** `send 正文` 可以发送与命令同名的文本。`reply 1` 仅为下一条设置 Slack 线程或原生引用，`Esc` 取消。`reply 1 正文` 立即回复一次。`thread 1` 用于阅读，不会自动改变下一条的目标。Telegram 和 WhatsApp 引用视图只覆盖已加载的消息。
- `react 1 👍`、`unreact 1 👍`、`edit 1 新正文` 等操作依平台而定。Slack 支持 `task @name YYYY-MM-DD 标题` 任务卡。`todo 1 [自定义标题]` 将当前消息关联到独立的 Todoist 列表。任务标题默认使用消息文本。
- `vim N` 从微信文件消息下载可读文档，调用 `x_notion` 保存副本，尝试同步至账号中唯一的 `WeChatFile` 收藏页，然后在 Git Vim 只读打开。支持的文档类型见 [x_notion](https://github.com/Bowen-Xue-ac2/x_notion)。普通会话刷新不会上传文件。
- `--offline` 只浏览本机记录。`--no-color` 或 `NO_COLOR=1` 禁用主题色。`Ctrl+Q` 退出。发送结果不明时请先核对原会话，客户端不会再次提交同一条发送命令。

## 依赖和本机数据

Slack 的 [连接配置和权限](https://github.com/Bowen-Xue-ac2/x_slack#connect-your-own-workspaces) 仍按工作区保存，兼容已有的脚本命令。微信使用手机授权的独立会话，运行时不需要桌面微信、WeFlow 或 OCR。电脑模式可能替换已登录的另一台电脑，平板模式也可能替换已有平板会话。

Telegram 使用 [gotd/cli v0.12.1](https://github.com/gotd/cli/releases/tag/v0.12.1) 的 `engines\tg.exe`，WhatsApp 使用 [wacli v0.31.0](https://github.com/openclaw/wacli/releases/tag/v0.31.0) 的 `engines\wacli.exe`。两个路径相对于 `x_chat.exe`。请保留各自的许可证。原生引擎在 `%LOCALAPPDATA%\X_work\chat\devices` 下各自保存本机配置和会话。账号绑定及最近消息索引使用 DPAPI。引擎自身的会话文件和 WhatsApp 数据库依赖目录访问权限，不能假设都已加密。不要发布或共享这些目录。

## 独立微信兼容视图

运行 `x_chat wechat` 可进入原微信视图。以下搜索和命令表仅适用于此入口。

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

需要 Windows、PowerShell 7、Git 和 Go 1.26 或更新版本。在固定且可写的目录内构建。

```powershell
.\build.ps1 test -HubRoot ..
.\build.ps1 vet -HubRoot ..
.\build.ps1 app -HubRoot ..
.\out\x_chat.exe --version
```

首次构建会拉取 [kevmo314/wechat-cli 的固定版本](https://github.com/kevmo314/wechat-cli/tree/1d57a4017d6896983944cf026be496ec93bc314c) 并校验 Go 模块。构建脚本通过 Go overlay 接入本项目的界面和存储，上游工作树保持只读。本仓库仅发布项目自身的源码、测试、文档和启动脚本。上游依赖不随仓库分发。

可以直接运行 `.\out\x_chat.exe`。如需 X_WORK 集成，将构建结果放到 `%LOCALAPPDATA%\Programs\X_work\x_chat.exe`，把 `windows` 下的两个启动脚本放入 `%LOCALAPPDATA%\Microsoft\WindowsApps`。已有安装请先备份。程序仍从构建目录读取本机记录。

## 数据范围

- 当前 Windows 用户的 DPAPI 保护会话、同步游标、消息批次、草稿、未读位置和归档选择。记录位于构建目录的 `.local/<SID>/<设备>/native/`。不要提交、发布或清理 `.local`。换目录构建会改变数据位置。手动下载的附件是普通本地文件。
- `x_chat db [db_storage目录]` 检查数据库格式。`x_chat local [db_storage目录]` 仅供浏览可直接读取的普通 SQLite 副本，和在线会话分开。增量读取参考 [WeFlow](https://github.com/hq07/WeFlow) 的会话基线与消息去重，以及[公开的数据库格式说明](https://github.com/bojieli/greenbubbles/blob/main/docs/WECHAT_DATABASE_FORMAT.md)。
- 实际可搜索范围取决于本机已同步的记录。没有完整桌面历史保证。暂不提供媒体上传、语音视频通话、支付或完整小程序功能。
