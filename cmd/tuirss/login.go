package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/brndnsh-labs/tuirss/internal/config"
	"github.com/brndnsh-labs/tuirss/internal/freshrss"
)

func (a *app) freshrssConfig(args []string, verb string) (config.FreshRSS, error) {
	switch {
	case len(a.cfg.FreshRSS) == 0:
		return config.FreshRSS{}, errors.New("no FreshRSS accounts yet: run `tuirss login` to connect one")
	case len(args) == 0 && len(a.cfg.FreshRSS) == 1:
		return a.cfg.FreshRSS[0], nil
	case len(args) == 1:
		for _, fc := range a.cfg.FreshRSS {
			if strings.EqualFold(fc.Name, args[0]) {
				return fc, nil
			}
		}
		return config.FreshRSS{}, fmt.Errorf("no FreshRSS account named %q in the config", args[0])
	default:
		var names []string
		for _, fc := range a.cfg.FreshRSS {
			names = append(names, fc.Name)
		}
		return config.FreshRSS{}, fmt.Errorf("usage: tuirss %s NAME (one of: %s)", verb, strings.Join(names, ", "))
	}
}

// cmdConnect asks for everything needed to add an account.
func cmdConnect(ctx context.Context, a *app) error {
	fmt.Fprint(a.errw, "Connect a FreshRSS account. First, in FreshRSS:\n"+
		"  1. Settings → Authentication: turn on “Allow API access”\n"+
		"  2. Settings → Profile → API management: set an API password\n\n")
	var answers [3]string
	for i, ask := range []struct {
		prompt string
		read   func(string) (string, error)
	}{{"Address (like https://freshrss.example.com): ", readLine}, {"Username: ", readLine}, {"API password: ", readPassword}} {
		var err error
		if answers[i], err = ask.read(ask.prompt); err != nil {
			return err
		}
		if answers[i] == "" {
			return errors.New("nothing entered, so nothing was saved")
		}
	}
	fmt.Fprintln(a.errw, "Checking…")
	if _, err := (connector{a.cfgPath, a.store}).Connect(ctx, answers[0], answers[1], answers[2]); err != nil {
		return err
	}
	fmt.Fprintln(a.out, "✓ Connected. Run `tuirss` to start reading.")
	return nil
}

func cmdLogin(ctx context.Context, a *app, args []string) error {
	if len(args) == 0 && len(a.cfg.FreshRSS) == 0 {
		return cmdConnect(ctx, a)
	}
	fc, err := a.freshrssConfig(args, "login")
	if err != nil {
		return err
	}
	src := freshrss.SecretFor(fc)
	if fc.PasswordCommand != "" {
		pw, err := src.Get(ctx)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.out, "Checking %s as %s (password from password_command)…\n", fc.URL, fc.Username)
		if err := freshrss.Verify(ctx, fc, pw); err != nil {
			return err
		}
		fmt.Fprintln(a.out, "✓ Logged in. Run `tuirss` to start reading.")
		return nil
	}

	fmt.Fprintf(a.errw, "FreshRSS API password for %s at %s\n", fc.Username, fc.URL)
	fmt.Fprintln(a.errw, "(this is the API password from Settings → Profile → API management, not your login password)")
	pw, err := readPassword("Password: ")
	if err != nil {
		return err
	}
	if pw == "" {
		return errors.New("no password entered")
	}
	fmt.Fprintln(a.errw, "Checking…")
	if err := freshrss.Verify(ctx, fc, pw); err != nil {
		return err
	}
	if err := src.Set(pw); err != nil {
		return err
	}
	fmt.Fprintln(a.out, "✓ Logged in and saved to your keyring. Run `tuirss` to start reading.")
	return nil
}

func cmdLogout(ctx context.Context, a *app, args []string) error {
	fc, err := a.freshrssConfig(args, "logout")
	if err != nil {
		return err
	}
	if err := freshrss.SecretFor(fc).Delete(); err != nil {
		return err
	}
	fmt.Fprintf(a.out, "Forgot the saved password for %s.\n", fc.Name)
	return nil
}

// stdin is shared, so that one prompt can't swallow the next one's answer.
var stdin = bufio.NewReader(os.Stdin)

func readLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func readPassword(prompt string) (string, error) {
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return strings.TrimSpace(string(b)), err
	}
	return readLine(prompt)
}
