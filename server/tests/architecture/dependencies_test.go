package architecture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const root = "stone-links/server/"
const access = root + "internal/access"
const module = root + "internal/modules/identity/"

type pkg struct {
	ImportPath string
	Deps       []string
	Imports    []string
}

func disallowed(source, dep string) bool {
	inside := strings.TrimPrefix(source, module)
	switch {
	case source == access || strings.HasPrefix(source, access+"/"):
		if dep == "golang.org/x/text/cases" || dep == "golang.org/x/text/unicode/norm" {
			return false
		}
		return strings.Contains(strings.Split(dep, "/")[0], ".") || strings.HasPrefix(dep, root)
	case dep == access:
		return false
	case inside == "domain" || strings.HasPrefix(inside, "domain/"):
		return strings.Contains(strings.Split(dep, "/")[0], ".") || strings.HasPrefix(dep, root)
	case inside == "port/inbound/delivery" && dep == module+"port/inbound":
		return false
	case strings.HasPrefix(inside, "port/") || strings.HasPrefix(inside, "application"):
		if strings.HasPrefix(dep, module+"domain") {
			return false
		}
		if strings.HasPrefix(inside, "application") && (strings.HasPrefix(dep, module+"port/") || strings.HasPrefix(dep, module+"application/")) {
			return false
		}
		return strings.HasPrefix(dep, root) || strings.Contains(strings.Split(dep, "/")[0], ".")
	case source == strings.TrimSuffix(module, "/") || strings.HasPrefix(source, module):
		return false
	case strings.HasPrefix(dep, module):
		if strings.HasPrefix(source, root+"internal/app") && strings.HasPrefix(dep, module+"adapter/inbound/") {
			return false
		}
		return !strings.HasPrefix(dep, module+"port/inbound")
	case dep == strings.TrimSuffix(module, "/"):
		return source != root+"internal/app"
	}
	return false
}

func violations(t *testing.T, tag, overlay string) []string {
	t.Helper()
	args := []string{"list", "-mod=readonly", "-json", "-tags=" + tag}
	if overlay != "" {
		args = append(args, "-overlay", overlay)
	}
	cmd := exec.Command("go", append(args, "./cmd/...", "./internal/...")...)
	cmd.Dir = "../.."
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %s: %v %s", tag, err, stderr.String())
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	var result []string
	count := 0
	for decoder.More() {
		var p pkg
		if err := decoder.Decode(&p); err != nil {
			t.Fatal(err)
		}
		count++
		for _, dep := range p.Deps {
			if strings.HasPrefix(dep, root+"tests/") || strings.HasPrefix(dep, root+"extensions/") || strings.HasPrefix(p.ImportPath, module) && strings.HasPrefix(dep, root+"internal/modules/") && !strings.HasPrefix(dep, module) {
				result = append(result, p.ImportPath+" -> transitive "+dep)
			}
		}
		for _, dep := range p.Imports {
			if disallowed(p.ImportPath, dep) {
				result = append(result, p.ImportPath+" -> "+dep)
			}
		}
	}
	if count < 10 {
		t.Fatal("missing package graph")
	}
	return result
}
func TestG05ModuleBoundaries(t *testing.T) {
	for _, tag := range []string{"", "integration"} {
		if blocked := violations(t, tag, ""); len(blocked) > 0 {
			t.Errorf("illegal imports %v", blocked)
		}
		dir := t.TempDir()
		files := map[string]string{}
		for i, pair := range [][2]string{
			{"../access", "gorm.io/gorm"},
			{"identity/domain", "gorm.io/gorm"},
			{"identity/application", root + "gen/identity/v1"},
			{"identity/port/inbound", "github.com/redis/go-redis/v9"},
			{"example", module + "adapter/outbound/postgres"},
		} {
			file, err := filepath.Abs("../../internal/modules/" + pair[0] + "/violation.go")
			if err != nil {
				t.Fatal(err)
			}
			replacement := filepath.Join(dir, fmt.Sprintf("bad%d.go", i))
			prefix := ""
			if tag != "" {
				prefix = "//go:build " + tag + "\n\n"
			}
			if err = os.WriteFile(replacement, []byte(fmt.Sprintf("%spackage %s\nimport _ %q\n", prefix, filepath.Base(pair[0]), pair[1])), 0600); err != nil {
				t.Fatal(err)
			}
			files[file] = replacement
		}
		data, _ := json.Marshal(map[string]any{"Replace": files})
		path := filepath.Join(dir, "overlay.json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		rejected := violations(t, tag, path)
		if len(rejected) != 5 {
			t.Fatalf("negative controls %q %v", tag, rejected)
		}
		t.Logf("build tags=%q rejected %v", tag, rejected)
	}
}
