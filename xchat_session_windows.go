package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gofrs/flock"
)

// The worker alone pulls the server cursor. UI windows tail the existing
// per-user, per-profile journal. No local network listener or message queue.
type wxHealth struct {
	State                                 string
	PID                                   int
	Updated, LastOK, Checked, AuthVersion int64
	Failures                              int
}
type wxPolicy struct {
	Disabled bool
	Wake     int64
}

func wxStamp(path string) int64 {
	if f, e := os.Stat(path); e == nil {
		return f.ModTime().UnixNano()
	}
	return 0
}
func wxPolicyFor(n nativeStore) (wxPolicy, error) {
	var p wxPolicy
	e := n.load("session-policy.json", &p)
	if errors.Is(e, os.ErrNotExist) {
		e = nil
	}
	return p, e
}
func wxGuard(n nativeStore, name string) *flock.Flock {
	return flock.New(filepath.Join(n.dir, "session-"+name+".lock"))
}
func wxRunning(n nativeStore) bool {
	g := wxGuard(n, "worker")
	defer g.Close()
	ok, e := g.TryLock()
	return e == nil && !ok
}
func wxStatus(n nativeStore) wxHealth {
	var h wxHealth
	_ = n.load("session-health.json", &h)
	if !wxRunning(n) {
		h.State = "stopped"
		h.PID = 0
	} else if h.Updated == 0 || h.PID == 0 {
		h.State = "starting"
	} else if time.Since(time.Unix(0, h.Updated)) > 100*time.Second {
		h.State = "stale"
	}
	return h
}
func (h wxHealth) hint() string {
	switch h.State {
	case "online":
		return ""
	case "login":
		return "微信授权失效 · pair 3 重新扫码"
	case "busy":
		return "其他微信窗口同步中 · 共享本机记录"
	case "network":
		return "网络中断 · 自动重连中"
	case "stopped":
		return "后台已停止 · session start"
	case "stale":
		return "后台无响应 · session status"
	case "error":
		return "同步异常 · 稍后重试"
	default:
		return "微信正在连接"
	}
}
func (h wxHealth) line() string {
	when := "—"
	if h.LastOK != 0 {
		when = time.Unix(0, h.LastOK).Local().Format("01-02 15:04:05")
	}
	return fmt.Sprintf("WeChat · %s · PID %d · 上次成功 %s  %s", h.State, h.PID, when, h.hint())
}
func wxEnsure(n nativeStore, force bool) error {
	start := wxGuard(n, "start")
	defer start.Close()
	if ok, e := start.TryLock(); e != nil {
		return e
	} else if !ok {
		return nil
	}
	p, e := wxPolicyFor(n)
	if e != nil {
		return e
	}
	if p.Disabled && !force {
		return nil
	}
	if force {
		p.Disabled = false
		p.Wake = time.Now().UnixNano()
		if e = n.save("session-policy.json", p); e != nil {
			return e
		}
	}
	if wxRunning(n) {
		return nil
	}
	state, e := n.state()
	if e != nil {
		return e
	}
	if state.Account == nil {
		return xNotPaired
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	profile := filepath.Base(filepath.Dir(n.dir))
	cmd := exec.Command(exe, "session", "worker", "--"+profile)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000 | 0x00000200, HideWindow: true}
	if e = cmd.Start(); e != nil {
		return e
	}
	return cmd.Process.Release()
}
func wxWait(ctx context.Context, n nativeStore, enabled bool, timeout time.Duration) error {
	until := time.Now().Add(timeout)
	for {
		if wxRunning(n) == enabled {
			return nil
		}
		if time.Now().After(until) {
			return errors.New("等待微信后台切换超时，请检查 session status")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(120 * time.Millisecond):
		}
	}
}
func wxControl(ctx context.Context, n nativeStore, op string) error {
	switch op {
	case "stop", "restart":
		guard := wxGuard(n, "start")
		if e := guard.Lock(); e != nil {
			return e
		}
		e := n.save("session-policy.json", wxPolicy{Disabled: true})
		guard.Close()
		if e != nil {
			return e
		}
		if e = wxWait(ctx, n, false, 40*time.Second); e != nil {
			return e
		}
		if op == "stop" {
			return nil
		}
	case "start":
	case "status", "":
		return nil
	default:
		return errors.New("session start | status | stop | restart")
	}
	if e := wxEnsure(n, true); e != nil {
		return e
	}
	return wxWait(ctx, n, true, 6*time.Second)
}
func xSessionCommand(ctx context.Context, args []string) int {
	var o xFlags
	op := "status"
	seen := false
	for _, arg := range args {
		switch arg {
		case "--tablet", "--desktop":
			o.device = strings.TrimPrefix(arg, "--")
		default:
			if seen {
				return 2
			}
			seen = true
			op = arg
		}
	}
	s, e := xDeviceStore(o)
	if e != nil {
		return xReport(e)
	}
	n, e := xOpenStore(s)
	if e != nil {
		return xReport(e)
	}
	if op == "worker" {
		if wxWorker(ctx, s, n) != nil {
			return 1
		}
		return 0
	}
	if e = wxControl(ctx, n, op); e != nil {
		fmt.Fprintln(os.Stderr, "x_chat · session start | status | stop | restart · "+xFailure(e))
		return 1
	}
	fmt.Println(wxStatus(n).line())
	return 0
}
func wxStep(h *wxHealth, p xPull, now int64) time.Duration {
	h.Checked = now
	if len(p.pages) > 0 || p.err == nil {
		h.LastOK = now
	}
	if p.err == nil {
		h.State = "online"
		h.Failures = 0
		h.AuthVersion = 0
		if p.more {
			return time.Second
		}
		return 5 * time.Second
	}
	if strings.Contains(xFailure(p.err), "login --renew") {
		h.State = "login"
		h.Failures = 0
		return 0
	}
	h.State = "error"
	if p.retry {
		h.State = "network"
	}
	h.Failures = min(7, h.Failures+1)
	return min(2*time.Minute, time.Second*3<<(h.Failures-1))
}
func wxPullOnce(ctx context.Context, s Store, n nativeStore, svc *chatService, h *wxHealth) time.Duration {
	gate := wxGuard(n, "sync")
	defer gate.Close()
	if ok, e := gate.TryLock(); e != nil || !ok {
		h.State = "busy"
		return 3 * time.Second
	}
	lock, e := s.readerLock()
	if e != nil {
		h.State = "busy"
		return 5 * time.Second
	}
	defer lock.Close()
	c, stop := context.WithTimeout(ctx, 35*time.Second)
	defer stop()
	result := xDrain(c, svc, 8)
	delay := wxStep(h, result, time.Now().UnixNano())
	if h.State == "login" {
		h.AuthVersion = wxStamp(filepath.Join(n.dir, "state.json"))
	}
	if result.err != nil {
		svc.close()
	}
	return delay
}
func wxWorker(parent context.Context, s Store, n nativeStore) error {
	g := wxGuard(n, "worker")
	defer g.Close()
	if ok, e := g.TryLock(); e != nil || !ok {
		return e
	}
	state, e := n.state()
	if e != nil {
		return e
	}
	if state.Account == nil || state.Account.Username == "" || state.Account.Profile != filepath.Base(s.Dir) {
		return xProfileMismatch
	}
	svc := &chatService{store: n, owner: state.Account.Username}
	defer svc.close()
	var h wxHealth
	_ = n.load("session-health.json", &h)
	h.PID = os.Getpid()
	h.Failures = 0
	if h.State != "login" {
		h.State = "starting"
	}
	path := filepath.Join(n.dir, "state.json")
	var next, heartbeat time.Time
	var wake int64
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	// A stop request cancels a blocked network read without killing the process.
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if p, e := wxPolicyFor(n); e == nil && p.Disabled {
					cancel()
					return
				}
			}
		}
	}()
	for ctx.Err() == nil {
		p, err := wxPolicyFor(n)
		if err != nil {
			return err
		}
		if p.Disabled {
			return nil
		}
		now := time.Now()
		changed := p.Wake != wake
		wake = p.Wake
		if h.State == "login" && h.AuthVersion != wxStamp(path) {
			h.State = "starting"
			next = time.Time{}
			svc.close()
		}
		if h.State != "login" && (changed || !now.Before(next)) {
			h.Updated = now.UnixNano()
			if e = n.save("session-health.json", h); e != nil {
				return e
			}
			delay := wxPullOnce(ctx, s, n, svc, &h)
			if ctx.Err() != nil {
				return nil
			}
			next = time.Now().Add(delay)
			heartbeat = time.Time{}
		}
		if time.Now().After(heartbeat) {
			h.Updated = time.Now().UnixNano()
			if e = n.save("session-health.json", h); e != nil {
				return e
			}
			heartbeat = time.Now().Add(30 * time.Second)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
	return nil
}

// Manual sync asks the single reader for a new committed batch. Never start a
// second network session or repeat a write after an ambiguous receipt.
func wxRequest(ctx context.Context, n nativeStore) int {
	if wxStatus(n).State == "login" {
		fmt.Println(wxStatus(n).line())
		return 3
	}
	guard := wxGuard(n, "start")
	if e := guard.Lock(); e != nil {
		return xReport(e)
	}
	before := time.Now().UnixNano()
	p, e := wxPolicyFor(n)
	if e == nil && !p.Disabled {
		p.Wake = before
		e = n.save("session-policy.json", p)
	}
	guard.Close()
	if p.Disabled {
		return 1
	}
	if e != nil {
		return xReport(e)
	}
	ctx, cancel := context.WithTimeout(ctx, 42*time.Second)
	defer cancel()
	for {
		h := wxStatus(n)
		if h.Checked >= before || h.State == "login" || h.State == "stopped" || h.State == "busy" {
			fmt.Println(h.line())
			if h.State == "online" {
				return 0
			}
			return 1
		}
		select {
		case <-ctx.Done():
			fmt.Println(h.line())
			return 1
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func wxSharedPull(a *xAccount) func(context.Context) xPull {
	count := -1
	return func(ctx context.Context) xPull {
		if ctx.Err() != nil {
			return xPull{err: ctx.Err()}
		}
		out := wxJournal(a, count)
		count = out.batches
		if out.health.State == "login" {
			out.wx.err = errors.New("session expired")
			out.wx.retry = true
		}
		return out.wx
	}
}
func wxJournal(a *xAccount, previous int) chatSync {
	n := a.store
	out := chatSync{n: 3, batches: previous, inboxStamp: wxStamp(filepath.Join(n.dir, "inbox.json"))}
	if e := wxEnsure(n, false); e != nil {
		out.wx.err = e
		out.wx.retry = true
		return out
	}
	out.health = wxStatus(n)
	files, e := filepath.Glob(filepath.Join(n.dir, "batches", "*.json"))
	if e != nil {
		out.wx.err = e
		out.wx.retry = true
		return out
	}
	if len(files) != previous {
		snap, e := n.chatSnapshot(a.owner)
		if e != nil {
			out.wx.err = e
			out.wx.retry = true
			return out
		}
		out.wx.pages = []chatSyncResult{{Messages: snap.Messages, Contacts: snap.Contacts}}
		out.batches = len(files)
	}
	return out
}
