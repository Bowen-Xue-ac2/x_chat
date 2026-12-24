package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/kevmo314/wechat-cli/internal/native"
)

type xRenewKey struct{}

func xRenewRequested(ctx context.Context) bool { return ctx.Value(xRenewKey{}) == true }

var xOtherOwner = errors.New("refused different account during renewal")

func xCheckRenewal(prior, next *native.Account) error {
	if next == nil || next.Username == "" {
		return xOtherOwner
	}
	if prior != nil && (prior.Username != next.Username || prior.Profile != next.Profile) {
		return xOtherOwner
	}
	return nil
}

func xFailure(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, xOtherOwner):
		return "新登录与原账号或设备类型不符，原会话记录已保留"
	case errors.Is(err, xDBLocation):
		return "未找到唯一的微信库，可指定本机 db_storage 目录"
	case errors.Is(err, xNoPlain):
		return "原始库未提供普通 SQLite 数据，使用 x_chat 进入已授权会话"
	case errors.Is(err, xDBSchema):
		return "当前 SQLite 库的表结构不受支持"
	case errors.Is(err, xDBInUse):
		return "当前数据库或日志不可读，请使用一致的可读副本"
	case errors.Is(err, xDBLimit):
		return "数据库增量超过本轮读取上限，同步位置已保留"
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "native api status -13") || strings.Contains(s, "session expired") || strings.Contains(s, "native session returned status -13;") {
		return "微信会话已过期，请运行 x_chat login --renew --window"
	}
	if status := regexp.MustCompile("native session returned status (-?[0-9]{1,7});").FindStringSubmatch(s); len(status) == 2 {
		return "微信会话未通过验证 · 状态 " + status[1] + " · x_chat login --renew --window"
	}
	if status := regexp.MustCompile("phone rejected or expired native login [(]status ([0-9]{1,5})[)]").FindStringSubmatch(s); len(status) == 2 {
		return "手机拒绝登录或二维码已过期 · 微信状态 " + status[1]
	}
	if status := regexp.MustCompile("native api status (-?[0-9]{1,7})").FindStringSubmatch(s); len(status) == 2 {
		return "微信服务未接受请求 · 状态 " + status[1]
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		name := filepath.Base(pe.Path)
		switch name {
		case "reader.lock", "state.lock", "state.json", "login.json", "native", "tablet":
		default:
			name = "private file"
		}
		return fmt.Sprintf("本机存储操作失败 · %s · %s · %v", pe.Op, name, pe.Err)
	}
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "已取消"
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(s, "expired"):
		return "授权或请求已过期"
	case strings.Contains(s, "already logged in"):
		return "已有本机登录记录。如需重新授权，请用 x_chat login --renew --window"
	case strings.Contains(s, "another read") || strings.Contains(s, "busy"):
		return "已有 x_chat 在同步，请先正常退出该会话"
	case strings.Contains(s, "verification") || strings.Contains(s, "challenge"):
		return "微信要求额外设备验证，客户端无法继续"
	case strings.Contains(s, "signature") || strings.Contains(s, "authentication tag"):
		return "服务验证失败，已停止"
	case strings.Contains(s, "cancel") || strings.Contains(s, "denied"):
		return "授权被取消或拒绝"
	case errors.As(err, &netErr) || strings.Contains(s, "eof"):
		return "微信网络连接中断"
	case strings.Contains(s, "record") || strings.Contains(s, "private") || strings.Contains(s, "私有"):
		return "本机私有记录不可用"
	case strings.Contains(s, "login") || strings.Contains(s, "account") || strings.Contains(s, "session"):
		return "微信未确认当前登录，请检查手机端设备授权"
	default:
		return "微信或本地服务未完成请求"
	}
}
func xLogin(ctx context.Context, store Store, keep bool) int {
	if !keep && (!term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stderr.Fd())) {
		fmt.Fprintln(os.Stderr, "登录需在本机交互终端操作，二维码不输出到管道。")
		return 2
	}
	if keep {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		xQRView = func(bits [][]bool) error { return xPresentQR(ctx, cancel, bits) }
		defer func() { xQRView = nil }()
	}
	device := filepath.Base(store.Dir)
	if device != "tablet" && device != "desktop" {
		return 2
	}
	label := "平板登录"
	if device == "desktop" {
		label = "电脑登录 · 可能让原桌面微信退出"
	}
	fmt.Fprintln(os.Stderr, "X_CHAT   /   微信 · "+label+"   ·   请仅在自己的手机上扫码")
	s, err := xOpenStore(store)
	if err == nil {
		login := wxGuard(s, "pair")
		defer login.Close()
		if ok, e := login.TryLock(); e != nil || !ok {
			fmt.Fprintln(os.Stderr, "微信配对已打开或暂不可用，请检查现有登录窗口")
			return 1
		}
		gate := wxGuard(s, "sync")
		defer gate.Close()
		lockCtx, end := context.WithTimeout(ctx, 38*time.Second)
		defer end()
		if ok, e := gate.TryLockContext(lockCtx, 100*time.Millisecond); e != nil || !ok {
			fmt.Fprintln(os.Stderr, "微信正在同步或配对，请稍后重试")
			return 1
		}
		err = nativeLogin(ctx, store, s, []string{"--profile", device, "--timeout", "6m"})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "未完成登录 · "+xFailure(err))
		return 1
	}
	if err = wxEnsure(s, true); err != nil {
		fmt.Fprintln(os.Stderr, "微信已登录，使用 x_chat session start 启动同步")
	}
	return 0
}
