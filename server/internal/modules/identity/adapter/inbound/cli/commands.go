// Package cli is the local maintenance entry point. No web registrations.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/google/uuid"
	"golang.org/x/term"
	"stone-links/server/internal/modules/identity/port/inbound"
)

func readSecret(input *os.File, prompt io.Writer) (string, error) {
	fd := int(input.Fd())
	if !term.IsTerminal(fd) {
		data, err := io.ReadAll(io.LimitReader(input, 4097))
		if err != nil || len(data) > 4096 {
			return "", errors.New("读取密码失败，请检查标准输入")
		}
		data = bytes.TrimSuffix(data, []byte("\n"))
		data = bytes.TrimSuffix(data, []byte("\r"))
		if len(data) == 0 || bytes.ContainsAny(data, "\r\n") {
			return "", errors.New("请从标准输入提供一行非空密码")
		}
		return string(data), nil
	}
	fmt.Fprint(prompt, "新密码（不回显） ")
	first, err := term.ReadPassword(fd)
	if err != nil {
		return "", errors.New("读取密码失败")
	}
	fmt.Fprint(prompt, "\n再次输入密码 ")
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(prompt)
	if err != nil || !bytes.Equal(first, second) {
		return "", errors.New("两次输入的密码不一致或确认输入失败")
	}
	return string(first), nil
}

func Run(ctx context.Context, s inbound.Service, action string) error {
	if action == "status" {
		n, maintainers, err := s.Status(ctx)
		if err != nil {
			return errors.New("cannot check database")
		}
		fmt.Printf("users=%d maintainers=%d\n", n, maintainers)
		if n > 0 && maintainers == 0 {
			return errors.New("no permanent maintainer, stop rollout and recover from backup")
		}
		return nil
	}
	if action == "cleanup" {
		n, err := s.Cleanup(ctx)
		if err == nil {
			fmt.Printf("cleaned=%d\n", n)
		}
		return err
	}
	if action != "recover-admin" {
		return errors.New("unknown command")
	}
	password, err := readSecret(os.Stdin, os.Stderr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	m := inbound.Meta{RequestID: uuid.NewString()}
	user, err := s.RecoverAdmin(ctx, m, os.Getenv("CONFIRM_ENV"), os.Getenv("ADMIN_ID"), os.Getenv("CONFIRM_ID"), os.Getenv("REASON"), password)
	if err != nil {
		var e *inbound.Error
		if errors.As(err, &e) {
			return fmt.Errorf("%s request_id=%s", e.Reason, m.RequestID)
		}
		return errors.New("maintenance failed")
	}
	fmt.Printf("account_id=%s request_id=%s\n", user.ID, m.RequestID)
	return nil
}
