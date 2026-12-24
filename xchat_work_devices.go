package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	"golang.org/x/term"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	telegramSlot  = 4
	whatsappSlot  = 5
	lastWorkspace = whatsappSlot
)

func deviceSlot(name string) int {
	switch strings.ToLower(name) {
	case "4", "tg", "tele", "telegram":
		return telegramSlot
	case "5", "wa", "whatsapp", "wacli":
		return whatsappSlot
	}
	return 0
}
func deviceName(n int) string {
	if n == telegramSlot {
		return "Telegram"
	}
	return "WhatsApp"
}

type deviceBinding struct {
	Slot  int
	Match string
	Self  string
}
type deviceRunner struct {
	tgMu     sync.Mutex
	n        int
	dir, exe string
	binding  deviceBinding
	runTest  func(context.Context, []string) (json.RawMessage, error)
}

func newDeviceRunner(n int) (*deviceRunner, error) {
	if n != telegramSlot && n != whatsappSlot {
		return nil, errors.New("选择 4 或 5")
	}
	root, e := os.UserCacheDir()
	if e != nil {
		return nil, e
	}
	bin, e := os.Executable()
	if e != nil {
		return nil, e
	}
	tool := "tg"
	if n == whatsappSlot {
		tool = "wacli"
	}
	d := &deviceRunner{n: n, dir: filepath.Join(root, "X_work", "chat", "devices", tool), exe: filepath.Join(filepath.Dir(bin), "engines", tool+".exe")}
	path := filepath.Join(d.dir, "account.bin")
	raw, e := readProtectedRecord(path)
	if e == nil {
		defer clear(raw)
		if json.Unmarshal(raw, &d.binding) != nil || d.binding.Slot != n || d.binding.Match == "" {
			return nil, errors.New("账号绑定无效")
		}
	} else if !os.IsNotExist(e) {
		return nil, errors.New("不能读取本机账号绑定")
	}
	return d, nil
}
func (d *deviceRunner) saveBinding(b deviceBinding) error {
	if e := os.MkdirAll(d.dir, 0700); e != nil {
		return e
	}
	raw, e := protectedRecord(b)
	if e != nil {
		return e
	}
	file, e := os.CreateTemp(d.dir, ".identity-")
	if e != nil {
		return e
	}
	defer os.Remove(file.Name())
	_, e = file.Write(raw)
	closed := file.Close()
	if e != nil {
		return e
	}
	if closed != nil {
		return closed
	}
	if e = os.Rename(file.Name(), filepath.Join(d.dir, "account.bin")); e == nil {
		d.binding = b
	}
	return e
}
func deviceMatch(n int, phone string) string {
	phone = strings.TrimPrefix(strings.TrimSpace(phone), "+")
	phone = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(phone)
	if len(phone) < 7 || len(phone) > 15 || phone[0] == '0' {
		return ""
	}
	for _, r := range phone {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("X_WORK/v1/%d/%s", n, phone))))
}
func (d *deviceRunner) bind(phone string) error {
	m := deviceMatch(d.n, phone)
	if m == "" {
		return errors.New("请使用含国家码的手机号")
	}
	if d.binding.Match != "" {
		if d.binding.Match == m {
			return nil
		}
		return errors.New("此工作区已绑定其他账号，未覆盖")
	}
	return d.saveBinding(deviceBinding{Slot: d.n, Match: m})
}
func (d *deviceRunner) command(ctx context.Context, args ...string) *exec.Cmd {
	prefix := []string{"--store", d.dir, "--json", "--timeout", "45s"}
	if d.n == telegramSlot {
		prefix = []string{"--config", filepath.Join(d.dir, "gotd.cli.yaml"), "--output", "json"}
	}
	cmd := exec.CommandContext(ctx, d.exe, append(prefix, args...)...)
	cmd.Dir = d.dir
	for _, p := range os.Environ() {
		k, _, _ := strings.Cut(p, "=")
		switch strings.ToUpper(k) {
		case "TG_ACCOUNT", "BOT_TOKEN", "TG_PASSWORD", "APP_HASH", "APP_ID", "TG_DEBUG", "WACLI_ACCOUNT", "WACLI_STORE_DIR", "WACLI_CONFIG", "WACLI_WEBHOOK_URL", "WACLI_EVENTS":
			continue
		}
		cmd.Env = append(cmd.Env, p)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.WaitDelay = 1200 * time.Millisecond
	return cmd
}
func devicePayload(raw []byte) (json.RawMessage, error) {
	var res struct {
		Data    json.RawMessage `json:"data"`
		Success *bool           `json:"success"`
	}
	if len(raw) > 64<<20 || json.Unmarshal(raw, &res) != nil || len(res.Data) == 0 || string(res.Data) == "null" || res.Success != nil && !*res.Success {
		return nil, errors.New("未取得完整回执")
	}
	return res.Data, nil
}
func (d *deviceRunner) run(ctx context.Context, args ...string) (json.RawMessage, error) {
	if d.n == telegramSlot {
		d.tgMu.Lock()
		defer d.tgMu.Unlock()
	}
	if d.runTest != nil {
		return d.runTest(ctx, args)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	cmd := d.command(ctx, args...)
	out, e := cmd.Output()
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			detail := strings.ToLower(string(exit.Stderr))
			if strings.Contains(detail, "flood_wait") || strings.Contains(detail, "rate limit") {
				return nil, errors.New("服务端限流 · 请稍后再试")
			}
			if strings.Contains(detail, "unauthorized") || strings.Contains(detail, "not authenticated") || strings.Contains(detail, "login first") {
				return nil, errors.New("需重新登录")
			}
		}
		return nil, errors.New(deviceName(d.n) + " 命令未完成")
	}
	// wacli serializes an empty contacts search as a successful null slice.
	if d.n == whatsappSlot && len(args) >= 3 && args[0] == "--read-only" && args[1] == "contacts" && args[2] == "search" {
		var result struct {
			Success bool
			Data    json.RawMessage
		}
		if json.Unmarshal(out, &result) == nil && result.Success && string(result.Data) == "null" {
			return json.RawMessage("[]"), nil
		}
	}
	return devicePayload(out)
}
func (d *deviceRunner) confirm(raw []byte) (string, error) {
	var v struct {
		Phone         string `json:"phone"`
		ID            int64  `json:"id"`
		Bot           bool   `json:"bot"`
		Authenticated bool   `json:"authenticated"`
		Linked        string `json:"linked_jid"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Bot {
		return "", errors.New("个人账号状态不可用")
	}
	var self string
	if d.n == telegramSlot && v.ID > 0 {
		self = fmt.Sprint(v.ID)
	}
	if d.n == whatsappSlot && v.Authenticated {
		phone, _, _ := strings.Cut(v.Linked, "@")
		phone, _, _ = strings.Cut(phone, ":")
		if v.Phone == "" {
			v.Phone = phone
		}
		if deviceMatch(d.n, phone) == deviceMatch(d.n, v.Phone) {
			self = phone
		}
	}
	if d.binding.Match == "" || self == "" || d.binding.Match != deviceMatch(d.n, v.Phone) || d.binding.Self != "" && d.binding.Self != self {
		return "", errors.New("账号未匹配，未接入任何会话")
	}
	return self, nil
}
func (d *deviceRunner) verify(ctx context.Context) (string, error) {
	args := []string{"whoami"}
	if d.n == whatsappSlot {
		args = []string{"--read-only", "auth", "status"}
	}
	raw, e := d.run(ctx, args...)
	if e != nil {
		return "", e
	}
	return d.confirm(raw)
}
func (d *deviceRunner) login(ctx context.Context) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) {
		return errors.New("请从本机终端登录")
	}
	if d.binding.Match == "" {
		fmt.Fprint(os.Stderr, "请输入预期手机号和国家码（隐藏） > ")
		raw, e := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		defer clear(raw)
		if e != nil {
			return e
		}
		if e = d.bind(string(raw)); e != nil {
			return e
		}
	}
	if _, e := os.Stat(d.exe); e != nil {
		return errors.New("本机缺少 " + deviceName(d.n) + " 引擎")
	}
	child, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	var args []string
	if d.n == telegramSlot {
		if _, e := os.Stat(filepath.Join(d.dir, "gotd.cli.yaml")); os.IsNotExist(e) {
			if e = d.command(child, "init").Run(); e != nil {
				return errors.New("tg init 失败")
			}
		}
		fmt.Fprintln(os.Stderr, "Telegram · 设置 → 设备 → 连接桌面设备")
		args = []string{"login"}
	} else {
		fmt.Fprintln(os.Stderr, "WhatsApp · 设置 → 已关联设备 → 关联设备")
		args = []string{"auth", "--idle-exit", "10s"}
	}
	cmd := d.command(child, args...)
	in, e := cmd.StdinPipe()
	if e != nil {
		return e
	}
	defer in.Close()
	log, e := cmd.StderrPipe()
	if e != nil {
		return e
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	if e = cmd.Start(); e != nil {
		return errors.New("无法启动登录界面")
	}
	// QR codes stay on the local console. Never send a password on argv.
	tmp := make([]byte, 4096)
	tail := ""
	for {
		n, readErr := log.Read(tmp)
		if n > 0 {
			chunk := string(tmp[:n])
			fmt.Fprint(os.Stderr, chunk)
			tail += chunk
			if d.n == telegramSlot && strings.Contains(tail, "2FA password:") {
				pw, pe := term.ReadPassword(int(os.Stdin.Fd()))
				fmt.Fprintln(os.Stderr)
				if pe != nil {
					cancel()
				} else {
					_, _ = in.Write(pw)
					_, _ = in.Write([]byte{'\n'})
				}
				clear(pw)
				tail = ""
			}
			if len(tail) > 64 {
				tail = tail[len(tail)-64:]
			}
		}
		if readErr != nil {
			break
		}
	}
	if cmd.Wait() != nil {
		return errors.New("配对没有完成，可重新选择该账号")
	}
	var self string
	if d.n == telegramSlot {
		data, err := devicePayload(out.Bytes())
		if err != nil {
			return err
		}
		self, e = d.confirm(data)
	} else {
		self, e = d.verify(child)
	}
	if e != nil {
		return e
	}
	b := d.binding
	b.Self = self
	if e = d.saveBinding(b); e != nil {
		return errors.New("账号已登录，本机核验无法保存")
	}
	fmt.Fprintln(os.Stderr, deviceName(d.n)+" · 已核对并连接")
	return nil
}
func pairDevices(ctx context.Context) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("请从本机终端配对")
	}
	in := bufio.NewReader(os.Stdin)
	for {
		fmt.Print("\n  ◆  X_WORK β   /   x_chat · 登录与配对\n\n")
		spaces, _ := loadWorkSpaces()
		for i, w := range spaces {
			if i < 2 {
				fmt.Printf("  %d   %-12s   %s\n", i+1, "Slack", xClean(w.Alias))
			}
		}
		label := "等待扫码"
		if s, e := xDeviceStore(xFlags{}); e == nil {
			if n, err := xOpenStore(s); err == nil {
				if a, err := n.state(); err == nil && a.Account != nil {
					h := wxStatus(n)
					label = h.State + " · " + h.hint()
					if h.State == "online" {
						label = "已连接 · 后台同步中"
					}
				}
			}
		}
		fmt.Printf("  3   %-12s   %s\n", "WeChat 微信", label)
		for n := 4; n <= 5; n++ {
			label := "等待扫码"
			if d, e := newDeviceRunner(n); e == nil && d.binding.Self != "" {
				label = "已绑定 · 选择可核验"
			}
			fmt.Printf("  %d   %-12s   %s\n", n, deviceName(n), label)
		}
		fmt.Print("\n  输入工作区编号并按 Enter · R 刷新 · Q 退出   > ")
		line, e := in.ReadString('\n')
		if e != nil {
			return e
		}
		input := strings.ToLower(strings.TrimSpace(line))
		if desk.Navigate(input) == desk.Home {
			return desk.ErrReturnHome
		}
		if input == "q" || input == "quit" || input == "cd .." || input == "cd" {
			return nil
		}
		if input == "r" || input == "" {
			continue
		}
		if err := pairOne(ctx, input); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
}
func pairOne(ctx context.Context, input string) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) {
		return errors.New("请从本机终端配对")
	}
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "1", "2":
		ws, e := loadWorkSpaces()
		if e != nil {
			return errors.New("Slack 配置不可用")
		}
		for i, w := range ws {
			if fmt.Sprint(i+1) == input {
				return workSlackLogin(ctx, w)
			}
		}
	case "3", "wechat", "wx", "weixin", "微信":
		s, e := xDeviceStore(xFlags{})
		if e != nil {
			return e
		}
		n, e := xOpenStore(s)
		if e != nil {
			return e
		}
		a, e := n.state()
		if e != nil {
			return e
		}
		if a.Account != nil {
			h := wxStatus(n)
			if h.State == "online" && time.Since(time.Unix(0, h.LastOK)) < 30*time.Second {
				fmt.Println("微信已在线 · 无需重复扫码")
				return nil
			}
			if h.State != "login" {
				if e = wxControl(ctx, n, "start"); e != nil {
					return e
				}
				if wxRequest(ctx, n) == 0 {
					return nil
				}
				if wxStatus(n).State != "login" {
					return errors.New("暂未核验微信授权 · 使用 x_chat session status 检查后台")
				}
			}
			ctx = context.WithValue(ctx, xRenewKey{}, true)
		}
		if xLogin(ctx, s, true) != 0 {
			return errors.New("未完成微信扫码，原本机记录保留")
		}
		return nil
	}
	if n := deviceSlot(input); n != 0 {
		d, e := newDeviceRunner(n)
		if e != nil {
			return e
		}
		if d.binding.Self != "" {
			check, stop := context.WithTimeout(ctx, 18*time.Second)
			_, e = d.verify(check)
			stop()
			if e == nil {
				fmt.Println(deviceName(n) + " · 已核验")
				return nil
			}
			if !strings.Contains(e.Error(), "需重新登录") {
				return e
			}
		}
		return d.login(ctx)
	}
	return errors.New("pair 1 / 2 / 3 / 4 / 5")
}
func deviceCommand(ctx context.Context, argv []string) (int, bool) {
	var e error
	switch {
	case len(argv) == 1 && argv[0] == "pair":
		e = pairDevices(ctx)
		if e == desk.ErrReturnHome {
			e = desk.ReturnHome(false, os.Getenv("NO_COLOR") != "")
		}
	case len(argv) == 2 && argv[0] == "pair":
		e = pairOne(ctx, argv[1])
	case len(argv) >= 3 && (argv[0] == "-w" || argv[0] == "--workspace") && deviceSlot(argv[1]) != 0 && (argv[2] == "bind-device" || argv[2] == "login" || argv[2] == "status"):
		d, err := newDeviceRunner(deviceSlot(argv[1]))
		if err != nil {
			e = err
			break
		}
		switch argv[2] {
		case "bind-device":
			if len(argv) != 4 || argv[3] != "--stdin" || term.IsTerminal(int(os.Stdin.Fd())) {
				return 2, true
			}
			b, readErr := io.ReadAll(io.LimitReader(os.Stdin, 64))
			defer clear(b)
			if readErr != nil {
				e = readErr
			} else {
				e = d.bind(string(b))
			}
		case "login":
			e = d.login(ctx)
		case "status":
			if d.binding.Self == "" {
				fmt.Println(deviceName(d.n) + " · 待登录")
				return 0, true
			}
			t, stop := context.WithTimeout(ctx, 30*time.Second)
			defer stop()
			if _, e = d.verify(t); e == nil {
				fmt.Println(deviceName(d.n) + " · 已核验")
			}
		}
	default:
		return 0, false
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1, true
	}
	return 0, true
}
