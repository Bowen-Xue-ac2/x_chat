package console

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	prompt "github.com/c-bata/go-prompt"
	"golang.org/x/term"
)

type Streams struct {
	In                    io.Reader
	Out, Err              io.Writer
	TTY, Color, TrueColor bool
	ReadSecret            func() (string, error)
	RawLine               func(string) (handled bool, err error)
}

func Standard() Streams {
	tty := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	return Streams{In: os.Stdin, Out: os.Stdout, Err: os.Stderr, TTY: tty,
		TrueColor: os.Getenv("WT_SESSION") != "" || os.Getenv("COLORTERM") == "truecolor" || os.Getenv("COLORTERM") == "24bit",
		Color:     tty,
		ReadSecret: func() (string, error) {
			if !tty {
				return "", errors.New("login needs an interactive terminal")
			}
			b, err := term.ReadPassword(int(os.Stdin.Fd()))
			defer clear(b)
			return strings.TrimSpace(string(b)), err
		},
	}
}

// Keep terminal control sequences in remote content from affecting the console.
func Safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)) {
			return -1
		}
		return r
	}, s)
}

// Split accepts quoted arguments. It never expands variables or runs a shell.
func Split(line string) ([]string, error) {
	var args []string
	var b strings.Builder
	var quote rune
	started := false
	flush := func() {
		if started {
			args = append(args, b.String())
			b.Reset()
			started = false
		}
	}
	chars := []rune(line)
	for i := 0; i < len(chars); i++ {
		r := chars[i]
		switch {
		case quote == 0 && unicode.IsSpace(r):
			flush()
		case quote == 0 && (r == '\'' || r == '"'):
			quote = r
			started = true
		case quote != 0 && r == quote:
			quote = 0
		case r == '\\' && i+1 < len(chars) && (chars[i+1] == '"' || chars[i+1] == '\'') && quote != '\'':
			i++
			b.WriteRune(chars[i])
			started = true
		default:
			b.WriteRune(r)
			started = true
		}
	}
	if quote != 0 {
		return nil, errors.New("unclosed quote")
	}
	flush()
	return args, nil
}

type Hint struct{ Text, Description string }

func (s Streams) Loop(prefix func() string, hints func([]string, string) []Hint, run func([]string) error) error {
	execute := func(line string) error {
		if s.RawLine != nil {
			if handled, err := s.RawLine(line); handled {
				return err
			}
		}
		args, err := Split(line)
		if err != nil {
			return err
		}
		if len(args) == 0 {
			return nil
		}
		return run(args)
	}
	done := func(line string) bool {
		switch strings.TrimSpace(line) {
		case "q", "quit", "exit":
			return true
		}
		return false
	}
	if !s.TTY {
		scanner := bufio.NewScanner(s.In)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		for scanner.Scan() {
			if done(scanner.Text()) {
				break
			}
			if err := execute(scanner.Text()); err != nil {
				return err
			}
		}
		return scanner.Err()
	}
	showCommands := false
	showOnTab := func(*prompt.Buffer) { showCommands = true }
	complete := func(d prompt.Document) []prompt.Suggest {
		text := d.TextBeforeCursor()
		show := showCommands
		showCommands = false
		if text == "" && !show {
			return nil
		}
		word := d.GetWordBeforeCursor()
		words := strings.Fields(strings.TrimSuffix(text, word))
		var items []prompt.Suggest
		for _, h := range hints(words, word) {
			items = append(items, prompt.Suggest{Text: h.Text, Description: h.Description})
		}
		return prompt.FilterHasPrefix(items, word, true)
	}
	opts := []prompt.Option{
		prompt.OptionLivePrefix(func() (string, bool) { return prefix() + " > ", true }),
		prompt.OptionMaxSuggestion(7),
		prompt.OptionAddKeyBind(prompt.KeyBind{Key: prompt.Tab, Fn: showOnTab}, prompt.KeyBind{Key: prompt.ControlI, Fn: showOnTab}),
		prompt.OptionSetExitCheckerOnInput(func(text string, enter bool) bool { return enter && done(text) }),
	}
	if s.Color {
		opts = append(opts, prompt.OptionPrefixTextColor(prompt.Cyan), prompt.OptionSuggestionBGColor(prompt.DarkGray),
			prompt.OptionSuggestionTextColor(prompt.Yellow), prompt.OptionDescriptionTextColor(prompt.LightGray),
			prompt.OptionDescriptionBGColor(prompt.DarkGray), prompt.OptionSelectedSuggestionBGColor(prompt.Blue))
	}
	// go-prompt restores normal terminal input before invoking the executor.
	prompt.New(func(line string) {
		if done(line) {
			return
		}
		if err := execute(line); err != nil {
			fmt.Fprintln(s.Err, s.Paint("203", "error"), Safe(err.Error()))
		}
	}, complete, opts...).Run()
	return nil
}
