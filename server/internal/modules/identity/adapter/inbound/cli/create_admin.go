package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/term"
	"stone-links/server/internal/modules/identity/port/inbound"
)

type CreateAdmin struct {
	Username, DisplayName string
}

type console struct {
	input          *os.File
	output, prompt io.Writer
}

const (
	readyURL    = "http://127.0.0.1:8080/readyz"
	notReady    = "服务未就绪，请检查服务、数据库迁移、权限目录和 Redis"
	initialized = "系统已经完成首位账号初始化，请通过管理后台创建用户和绑定角色"
)

// Probe the running process in this container, including its migration,
// catalog and cache checks. Never send a credential to the HTTP service.
func ready(ctx context.Context, url string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	client := http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 16))
	return err == nil && response.StatusCode == http.StatusOK && string(body) == "ready\n"
}

func (a CreateAdmin) Run(ctx context.Context, service inbound.Service, env string) error {
	return a.run(ctx, service, env, readyURL, console{os.Stdin, os.Stdout, os.Stderr})
}

func (a *CreateAdmin) readAccount(c console, env string, users int64) error {
	if !term.IsTerminal(int(c.input.Fd())) {
		if a.Username == "" || a.DisplayName == "" {
			return errors.New("非交互模式需要同时指定 --username 和 --name")
		}
		return nil
	}
	fmt.Fprintf(c.prompt, "Stone Links · 创建首位超级管理员\n当前环境    %s\n当前用户数  %d\n\n", env, users)
	if a.Username == "" && a.DisplayName == "" {
		reader := bufio.NewReader(c.input)
		for _, field := range []struct {
			label string
			value *string
		}{{"用户名", &a.Username}, {"姓名", &a.DisplayName}} {
			fmt.Fprintf(c.prompt, "请输入%s  ", field.label)
			line, more, err := reader.ReadLine()
			if err != nil || more || strings.TrimSpace(string(line)) == "" {
				return fmt.Errorf("请提供有效的%s", field.label)
			}
			*field.value = string(line)
		}
	}
	fmt.Fprintln(c.prompt, "密码须为 15 至 128 个字符，首尾空格保留。")
	return nil
}

func (a CreateAdmin) run(ctx context.Context, service inbound.Service, env, url string, c console) error {
	meta := inbound.Meta{RequestID: uuid.NewString()}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	users, maintainers, err := service.Status(check)
	cancel()
	if err != nil {
		return errors.New(notReady)
	}
	if users > 0 {
		service.RecordFailure(ctx, meta, inbound.BootstrapAdmin, "", "INVALID_USER_STATE")
		if maintainers == 0 {
			return fmt.Errorf("已有用户但没有可用维护账号，请停止开通并按运维手册恢复。request_id=%s", meta.RequestID)
		}
		return fmt.Errorf("%s。request_id=%s", initialized, meta.RequestID)
	}
	if !ready(ctx, url) {
		return errors.New(notReady)
	}

	if err := a.readAccount(c, env, users); err != nil {
		return err
	}
	password, err := readSecret(c.input, c.prompt)
	if err != nil {
		return err
	}

	// Input can take arbitrarily long. Recheck readiness after it; the
	// application still checks emptiness under the database lock.
	if !ready(ctx, url) {
		return errors.New(notReady)
	}
	write, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	user, err := service.BootstrapAdmin(write, meta, a.Username, a.DisplayName, password)
	if err != nil {
		return createError(err, meta.RequestID)
	}
	fmt.Fprintf(c.output, "✓ 已创建用户 %s（%s）并完成初始角色绑定\n身份  超级管理员，自动获得当前及未来所有业务模块的权限\n状态  已启用\n✓ 审计记录已保存\naccount_id=%s request_id=%s\n请通过管理后台登录。\n",
		user.Username, user.DisplayName, user.ID, meta.RequestID)
	return nil
}

func createError(err error, requestID string) error {
	var e *inbound.Error
	if !errors.As(err, &e) {
		return fmt.Errorf("创建失败，请核对审计记录。request_id=%s", requestID)
	}
	message := "创建失败，请检查服务状态和审计记录"
	switch e.Reason {
	case "INVALID_ARGUMENT":
		message = "用户名或姓名格式不正确"
	case "INVALID_USER_STATE":
		message = initialized
	case "PASSWORD_POLICY":
		message = "密码不符合要求，请使用 15 至 128 个字符，避免常见密码或与用户名相同"
	case "OUTCOME_UNKNOWN":
		message = "提交结果未知，请先核对审计记录，切勿直接重试"
	}
	return fmt.Errorf("%s。%s request_id=%s", message, e.Reason, requestID)
}
