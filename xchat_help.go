package main

import "strings"

func xUsage(plain bool) string {
	v := xScreen{color: !plain, book: &xBook{owner: "active"}}
	var lines []string
	lines = append(lines, "", v.title("x_chat  "+xVersion+"   /   Slack · 微信 · Telegram · WhatsApp"), workGuide, "", "  x_chat --demo   ·   x_chat -w 1   ·   x_chat -w 2 login   ·   x_chat home --summary", "  x_chat pair   ·   x_chat -w 4 login   ·   x_chat -w 5 status", "  x_chat wechat   ·   微信独立兼容视图", "")
	for _, row := range [][2]string{
		{"x_chat pair [1|2|3|4|5]", "统一登录入口 · 3 微信 · 4 Telegram · 5 WhatsApp"},
		{"x_chat session status|start|stop|restart", "微信常驻同步 · stop 后保持停用，直到 start"},
		{"x_chat  /  x_work chat", "搜索联系人和聊天记录 · 未读集合 · 持续收取"},
		{"x_chat tui  /  x_chat chat", "统一工作台 · 查看对话底部时同步本地已读"},
		{"x_chat --offline  /  x_chat tui --offline", "仅浏览本机消息"},
		{"x_chat login --window", "手机微信扫码确认。默认电脑模式，可能替换原桌面登录"},
		{"x_chat login --tablet --window", "使用独立平板目录。可能替换原平板登录"},
		{"x_chat login --renew --window", "原会话过期时重新扫码。同一账号验证通过后保存"},
		{"x_chat status", "仅统计本机记录，不验证网络登录"},
		{"x_chat sync --summary", "同步到本机并核对归档，只输出数量"},
		{"x_chat check --to filehelper", "核对指定对话的发送回执和同步回显"},
		{"x_chat check --name 姓名", "精确匹配联系人并显示统计"},
		{"x_chat send --to ID", "从标准输入读取 UTF-8 正文，直接发送一次"},
		{"x_chat send --name 姓名", "只向唯一匹配的个人联系人发送一次"},
		{"x_chat send --to ID --dry-run", "检查收件人和正文，不发送"},
		{"x_chat db [db_storage目录]", "检查本机数据库格式，不输出账号或消息"},
		{"x_chat local [db_storage目录]", "浏览普通 SQLite 副本，独立于在线会话"},
		{"--desktop / --tablet", "显式选择设备。两种会话均存在时必须指定"},
		{"--no-color / NO_COLOR=1", "关闭主题颜色"},
		{"--version / --help", "版本 / 帮助"},
	} {
		lines = append(lines, "  "+v.blue(row[0])+"  "+v.dim(row[1]))
	}
	lines = append(lines, "", v.title("PowerShell"), "  '你好' | x_chat send --to filehelper --dry-run   "+v.dim("移除 --dry-run 即发送"), "", v.help(), "", v.title("全屏聊天"),
		"  Ctrl+K 搜索    Tab 切换未读、会话、联系人、归档    Alt+A 归档或移回",
		"  ↑↓ 选消息    Ctrl+R 引用    Ctrl+X 取消引用    Alt+J 定位原文",
		"  Enter 发送    Alt+Enter 换行    Esc 返回    Alt+C 联系人管理",
		"  Ctrl+O 附件    Ctrl+E 详情    Alt+S 刷新    Ctrl+G 帮助    Ctrl+Q 退出",
		"", "  "+v.dim("非官方微信客户端。授权与消息归档由本机 Windows 用户保护。"))
	return strings.Join(lines, "\n")
}
