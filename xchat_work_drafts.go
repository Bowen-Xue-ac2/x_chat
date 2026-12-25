package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/drafts"
	"github.com/Bowen-Xue-ac2/x_work/todo"
)

type chatReference struct {
	Reply string
	Card  bool
}

func (m *workChat) draftOwner() string {
	n := m.ws
	if m.demo {
		return fmt.Sprintf("demo-%d", n)
	}
	switch {
	case n > 0 && n < 3 && m.spaces[n] != nil && m.spaces[n].self != "":
		return "slack/" + m.spaces[n].Team + "/" + m.spaces[n].self
	case n == 3 && m.book != nil && m.book.owner != "":
		return "wx/" + m.book.owner
	case n >= telegramSlot && n <= lastWorkspace && m.mobile[n] != nil && m.mobile[n].Self != "":
		return deviceName(n) + "/" + m.mobile[n].Self
	}
	return ""
}
func (m *workChat) messageDraft(text string, ref chatReference) (drafts.Store, *drafts.Entry, error) {
	s, err := drafts.Local()
	if err != nil {
		return s, nil, err
	}
	account := m.draftOwner()
	if m.view != "topic" || m.peer == "" || account == "" {
		return s, nil, errors.New("先打开已登录的会话")
	}
	d := drafts.New("chat", account, m.peer, m.path())
	d.Body = []byte(text)
	d.Extra, err = json.Marshal(ref)
	return s, d, err
}
func (m *workChat) keepInput() bool {
	text := m.field.Value()
	if m.view != "topic" || strings.TrimSpace(text) == "" {
		return true
	}
	s, d, err := m.messageDraft(text, chatReference{Reply: m.reply.id})
	if err != nil || s.Save(d) != nil {
		m.notice = "草稿未写入 · 已保留输入"
		return false
	}
	m.field.Reset()
	m.choices = nil
	m.frozen = nil
	m.reply = workKey{}
	m.notice = "本机草稿 " + d.ID + " · recover " + d.ID
	return true
}
func (m *workChat) composeVim(initial string, ref chatReference) tea.Cmd {
	s, d, err := m.messageDraft(initial, ref)
	if err != nil {
		return m.fail(err.Error())
	}
	parts, err := drafts.Vim()
	if err != nil {
		return m.fail(err.Error())
	}
	name, err := s.Begin(d, ".md", d.Body)
	if err != nil {
		return m.fail("无法创建本机草稿")
	}
	cmd := exec.Command(parts[0], append(parts[1:], "--", name)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	m.loading = true
	return tea.ExecProcess(cmd, func(runErr error) tea.Msg {
		if err := s.Finish(d); err != nil {
			return workDone{nil, fmt.Errorf("草稿 %s · %w", d.ID, err)}
		}
		if runErr != nil {
			return workDone{nil, fmt.Errorf("Vim 异常退出 · 草稿 %s", d.ID)}
		}
		if strings.TrimSpace(string(d.Body)) == "" || string(d.Body) == initial {
			_ = s.Drop(d.ID)
			return workDone{func() { m.notice = "无修改 · 未发送" }, nil}
		}
		return workDone{func() { m.reply = workKey{}; m.notice = "已存本机 · 未发送 · send-draft " + d.ID }, nil}
	})
}

func (m *workChat) savedMessage(cmd, id string) tea.Cmd {
	if m.view == "page" && m.prev == "topic" {
		m.back()
	}
	if m.view != "topic" || m.peer == "" || m.draftOwner() == "" {
		return m.fail("先打开原会话")
	}
	s, err := drafts.Local()
	if err != nil {
		return m.fail("本机草稿不可用")
	}
	if cmd == "drafts" {
		entries, err := s.List("chat", m.draftOwner())
		if err != nil {
			return m.fail(err.Error())
		}
		lines := []string{"本机草稿 · " + m.path(), "recover ID · vim-draft ID · send-draft ID"}
		for _, d := range entries {
			if d.Target == m.peer {
				lines = append(lines, d.ID+"  "+d.Updated.Local().Format("01-02 15:04")+"  "+d.State)
			}
		}
		if len(lines) == 2 {
			lines = append(lines, "此会话没有草稿")
		}
		m.show(strings.Join(lines, "\n"))
		return nil
	}
	d, err := s.Load(id)
	if err != nil || d.App != "chat" || d.Account != m.draftOwner() || d.Target != m.peer {
		return m.fail("找不到本会话草稿 · drafts")
	}
	var ref chatReference
	if json.Unmarshal(d.Extra, &ref) != nil {
		return m.fail("草稿目标无效")
	}
	body := strings.ReplaceAll(string(d.Body), "\r\n", "\n")
	if cmd == "recover" {
		label := d.Label + " · " + d.State
		if ref.Reply != "" {
			label += " · 引用 " + ref.Reply
		}
		if ref.Card {
			label += " · Slack 任务卡"
		}
		if d.State == "unconfirmed" {
			label += " · 先核对聊天记录，避免重复发送"
		}
		m.show(todo.Clean(label) + "\n" + todo.Clean(body))
		return nil
	}
	if cmd == "vim-draft" {
		return m.composeVim(body, ref)
	}
	if cmd != "send-draft" || m.offline || d.State == "editor" || d.State == "sent" || !xValidText(body) {
		return m.fail("草稿无法发送 · 请用 vim-draft ID 检查")
	}
	if d.State == "unconfirmed" {
		return m.fail("回执未确认 · 请先核对会话，再使用 vim-draft ID 修改后另存")
	}
	if m.reply.id != "" && m.reply.id != ref.Reply {
		return m.fail("引用冲突 · Esc 取消")
	}
	if ref.Card && m.ws >= 3 {
		return m.fail("只支持 Slack 任务卡")
	}
	reply := workKey{}
	if ref.Reply != "" {
		reply = workKey{ws: m.ws, peer: m.peer, id: ref.Reply}
	}
	return m.postCheckpoint(body, ref.Card, reply, d)
}

// A send is never replayed on startup. Only a confirmed receipt clears its copy.
func (m *workChat) postCheckpoint(text string, card bool, reply workKey, d *drafts.Entry) tea.Cmd {
	if m.demo && d == nil {
		return m.postText(text, card, reply)
	}
	var s drafts.Store
	var err error
	if d == nil {
		s, d, err = m.messageDraft(text, chatReference{reply.id, card})
	} else {
		s, err = drafts.Local()
	}
	if err != nil {
		return m.fail("无法核验草稿账号 · 未发送")
	}
	d.State = "unconfirmed"
	if err = s.Save(d); err != nil {
		return m.fail("草稿保存失败 · 未发送")
	}
	run := m.postText(text, card, reply)
	if run == nil {
		d.State = "local"
		_ = s.Save(d)
		m.notice += " · drafts " + d.ID
		return nil
	}
	return func() tea.Msg {
		result, ok := run().(workDone)
		if !ok || result.err != nil {
			reason := "回执未确认"
			if result.err != nil {
				reason = todo.Clean(result.err.Error())
			}
			return workDone{nil, fmt.Errorf("草稿 %s · 先核对会话 · %s", d.ID, reason)}
		}
		if err := s.Drop(d.ID); err != nil {
			d.State = "sent"
			_ = s.Save(d)
			return workDone{func() {
				if result.apply != nil {
					result.apply()
				}
				m.notice += " · 本机副本未清理，勿重复发送"
			}, nil}
		}
		return result
	}
}
