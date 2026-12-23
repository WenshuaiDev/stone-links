// Command stone runs local maintenance tasks in the service container.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"stone-links/server/internal/app"
	"stone-links/server/internal/assembly"
)

var version = "dev"

const help = `Stone Links 运维工具

  stone create admin    在服务就绪且没有用户时创建首位超级管理员
  stone transfer admin  交接超级管理员，需原持有人确认
  stone help            显示帮助
  stone version         显示版本

创建时按提示输入用户名、姓名和两遍密码，密码不回显。
自动化调用请使用 stone create admin --username 用户名 --name 姓名，
并通过受保护的标准输入传入一行密码。
交接时按顺序逐行输入环境名、原账号 ID、接任账号 ID、接任账号 ID 复核、
交接事由和原账号当前密码。请勿在命令行中传入密码。`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "stone:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		args = []string{"help"}
	}
	if len(args) == 1 {
		switch args[0] {
		case "help", "-h", "--help":
			fmt.Fprintln(out, help)
			return nil
		case "version", "--version":
			fmt.Fprintln(out, "stone", version)
			return nil
		}
	}
	if len(args) >= 2 && args[0] == "create" && args[1] == "admin" {
		username, name, err := adminArgs(args[2:])
		if err != nil {
			return err
		}
		return app.CreateAdmin(context.Background(), username, name, assembly.Selected())
	}
	if len(args) == 2 && args[0] == "transfer" && args[1] == "admin" {
		return app.TransferAdmin(context.Background(), assembly.Selected())
	}
	return errors.New("命令无效，请运行 stone help 查看用法")
}

// Do not include unrecognized arguments in errors. They may contain secrets.
func adminArgs(args []string) (string, string, error) {
	if len(args) == 0 {
		return "", "", nil
	}
	usage := errors.New("请运行 stone create admin，或同时指定 --username 和 --name。密码只能通过终端或标准输入提供")
	if len(args) != 4 {
		return "", "", usage
	}
	var username, name string
	for i := 0; i < len(args); i += 2 {
		value := args[i+1]
		if strings.TrimSpace(value) == "" || strings.HasPrefix(value, "--") {
			return "", "", usage
		}
		switch args[i] {
		case "--username":
			username = value
		case "--name":
			name = value
		default:
			return "", "", usage
		}
	}
	if username == "" || name == "" {
		return "", "", usage
	}
	return username, name, nil
}
