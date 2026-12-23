package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/term"
	"stone-links/server/internal/modules/identity/port/inbound"
)

func TransferAdmin(ctx context.Context, service inbound.Service, env string) error {
	return transfer(ctx, service, env, readyURL, console{os.Stdin, os.Stdout, os.Stderr})
}

// The last input line is always the old holder's password. Never put it in
// flags, environment variables, an audit event or a diagnostic message.
func readHandover(c console, env string) (inbound.Handover, string, error) {
	var q inbound.Handover
	fd := int(c.input.Fd())
	tty := term.IsTerminal(fd)
	if tty {
		fmt.Fprintf(c.prompt, "Stone Links · 交接超级管理员\n当前环境  %s\n交接后原账号失去超级管理员身份，双方需要重新登录。\n", env)
	}
	r := bufio.NewReader(c.input)
	for _, field := range []struct {
		label string
		value *string
	}{
		{"当前环境名", &q.Environment},
		{"原超级管理员账号 ID", &q.FromID},
		{"已启用且已设密的接任账号 ID", &q.ToID},
		{"接任账号 ID 以复核", &q.ConfirmID},
		{"交接事由或工单号（请勿输入敏感信息）", &q.Reason},
	} {
		if tty {
			fmt.Fprintf(c.prompt, "请输入%s  ", field.label)
		}
		line, more, err := r.ReadLine()
		if err != nil || more || strings.TrimSpace(string(line)) == "" {
			return q, "", fmt.Errorf("请提供有效的%s", field.label)
		}
		*field.value = strings.TrimSpace(string(line))
	}
	if q.Environment != env || q.FromID == q.ToID || q.ToID != q.ConfirmID {
		return q, "", errors.New("环境或账号复核失败，请确认原账号和接任账号不同且接任账号 ID 两次输入一致")
	}
	if tty {
		fmt.Fprint(c.prompt, "输入原超级管理员当前密码以确认交接（不回显）  ")
		secret, err := term.ReadPassword(fd)
		fmt.Fprintln(c.prompt)
		if err != nil || len(secret) == 0 {
			return q, "", errors.New("读取密码失败")
		}
		return q, string(secret), nil
	}
	secret, more, err := r.ReadLine()
	if err != nil || more || len(secret) == 0 {
		return q, "", errors.New("请从标准输入提供一行非空密码")
	}
	password := string(secret)
	if _, err := r.ReadByte(); err != io.EOF {
		return q, "", errors.New("交接不接受多余输入")
	}
	return q, password, nil
}

func transfer(ctx context.Context, s inbound.Service, env, url string, c console) error {
	if !ready(ctx, url) {
		return errors.New(notReady)
	}
	m := inbound.Meta{RequestID: uuid.NewString()}
	q, password, err := readHandover(c, env)
	if err != nil {
		s.RecordFailure(ctx, m, inbound.TransferAdmin, q.ToID, "INVALID_ARGUMENT")
		return fmt.Errorf("%w。request_id=%s", err, m.RequestID)
	}
	if !ready(ctx, url) {
		s.RecordFailure(ctx, m, inbound.TransferAdmin, q.ToID, "DEPENDENCY_UNAVAILABLE")
		return fmt.Errorf("%s。request_id=%s", notReady, m.RequestID)
	}
	write, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err = s.TransferAdmin(write, m, q, password); err != nil {
		return handoverError(err, m.RequestID)
	}
	fmt.Fprintf(c.output, "✓ 超级管理员已交接，双方原会话均已失效，请重新登录。\nprevious_account_id=%s account_id=%s request_id=%s\n", q.FromID, q.ToID, m.RequestID)
	return nil
}

func handoverError(err error, requestID string) error {
	message := "交接失败，请核对账号及审计记录"
	var e *inbound.Error
	if errors.As(err, &e) {
		switch e.Reason {
		case "INVALID_ARGUMENT":
			message = "请核对环境和账号 ID，交接事由须为 1 至 256 个字符"
		case "FORBIDDEN", "CURRENT_PASSWORD_INVALID":
			message = "请核对原超级管理员账号及当前密码"
		case "USER_NOT_FOUND", "INVALID_USER_STATE":
			message = "请核对双方账号是否已启用、已设密且未发生变更"
		case "RATE_LIMITED":
			message = "操作过于频繁，请稍后再试"
		case "OUTCOME_UNKNOWN":
			message = "提交结果未知，请先核对审计记录，切勿直接重试"
		}
	}
	return fmt.Errorf("%s。request_id=%s", message, requestID)
}
