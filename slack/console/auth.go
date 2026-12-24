package console

import (
	"errors"
	"fmt"
	"os"
	"strings"

	keyring "github.com/zalando/go-keyring"
)

// The account is a stable identifier, never an editable display name.
type Credentials struct {
	Get func(service, account string) (string, error)
	Set func(service, account, secret string) error
	Env func(string) string
}

func Keychain() Credentials {
	return Credentials{Get: keyring.Get, Set: keyring.Set, Env: os.Getenv}
}

func (k Credentials) Token(account, variable string) (string, error) {
	if token := strings.TrimSpace(k.Env(variable)); token != "" {
		return token, nil
	}
	token, err := k.Get("x_slack", account)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return "", errors.New("open your OS credential store or set " + variable)
	}
	if strings.TrimSpace(token) == "" {
		return "", fmt.Errorf("run login or set %s", variable)
	}
	return strings.TrimSpace(token), nil
}

func (k Credentials) Login(s Streams, account, variable string, verify func(string) error) error {
	if !s.TTY || s.ReadSecret == nil {
		return errors.New("login needs an interactive terminal")
	}
	if strings.TrimSpace(k.Env(variable)) != "" {
		return fmt.Errorf("%s already overrides stored credentials; unset it before login", variable)
	}
	fmt.Fprint(s.Err, "Token (hidden) > ")
	token, err := s.ReadSecret()
	fmt.Fprintln(s.Err)
	if err != nil || token == "" {
		return errors.New("no token entered")
	}
	if err := verify(token); err != nil {
		return err
	}
	if err := k.Set("x_slack", account, token); err != nil {
		return errors.New("could not save to OS credential store")
	}
	fmt.Fprintln(s.Out, "Verified and saved in the OS credential store.")
	return nil
}
