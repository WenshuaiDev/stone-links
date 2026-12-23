package main

import (
	"strings"
	"testing"
)

func TestOfflineCommands(t *testing.T) {
	t.Setenv("STONE_ENV", "")
	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, "stone create admin"},
		{[]string{"help"}, "--username"},
		{[]string{"help"}, "stone transfer admin"},
		{[]string{"version"}, "stone " + version},
	} {
		var output strings.Builder
		if err := run(test.args, &output); err != nil || !strings.Contains(output.String(), test.want) {
			t.Errorf("command %q returned %q, %v", test.args, output.String(), err)
		}
	}
}

func TestAdminArgs(t *testing.T) {
	if user, name, err := adminArgs(nil); err != nil || user != "" || name != "" {
		t.Fatal("interactive form rejected")
	}
	for _, args := range [][]string{
		{"--username", "ops.first", "--name", "运维 一组"},
		{"--name", "运维 一组", "--username", "ops.first"},
	} {
		if user, name, err := adminArgs(args); err != nil || user != "ops.first" || name != "运维 一组" {
			t.Fatal("account flags rejected")
		}
	}
}

func TestRejectArgumentsWithoutEcho(t *testing.T) {
	for _, args := range [][]string{
		{"do-not-echo"},
		{"version", "do-not-echo"},
		{"transfer", "admin", "do-not-echo"},
		{"transfer", "admin", "--password=do-not-echo"},
		{"create", "admin", "--password=do-not-echo"},
		{"create", "admin", "--password", "do-not-echo", "--name", "test"},
		{"create", "admin", "--username", "do-not-echo"},
		{"create", "admin", "--username", "do-not-echo", "--username", "second"},
		{"create", "admin", "--username", "user", "--name", "--password=do-not-echo"},
	} {
		var output strings.Builder
		if err := run(args, &output); err == nil || strings.Contains(err.Error(), "do-not-echo") || output.Len() != 0 {
			t.Fatal("unsafe argument handling")
		}
	}
}
