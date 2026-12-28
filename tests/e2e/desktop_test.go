// Package e2e exercises the native desktop entry point in an isolated process.
// The automation plugin is linked into this test executable only.
package e2e_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	_ "github.com/egoist/mygo/plugins/automation"
	"github.com/weilence/mailvell/internal/app"
	"github.com/weilence/mailvell/internal/mailcache"
	"github.com/weilence/mailvell/internal/mailcore"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--mailvell-test-desktop" {
		root := os.Args[2]
		store, err := mailcore.DefaultStore()
		cache, cacheErr := mailcache.DefaultDir()
		// Fail closed if the OS ignored the isolated profile. Never launch with
		// existing accounts or use the desktop user's system keyring.
		for _, path := range []string{store.Path, cache} {
			rel, e := filepath.Rel(root, path)
			if err != nil || cacheErr != nil || e != nil || !filepath.IsLocal(rel) {
				panic("desktop fixture is not isolated")
			}
			if _, e = os.Stat(path); !os.IsNotExist(e) {
				panic("desktop fixture must start empty")
			}
		}
		app.Run()
		return
	}
	os.Exit(m.Run())
}

func TestFirstLaunch(t *testing.T) {
	if os.Getenv("MAILVELL_E2E") != "1" {
		t.Skip("set MAILVELL_E2E=1 in a desktop session")
	}
	dir, err := os.MkdirTemp("", "mv-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "ui.sock")
	cli := filepath.Join(dir, "mygo-automation")
	if runtime.GOOS == "windows" {
		cli += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-o", cli, "github.com/egoist/mygo/plugins/automation/cmd/mygo-automation")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	env := append(os.Environ(), "HOME="+dir, "USERPROFILE="+dir, "APPDATA="+dir, "LOCALAPPDATA="+dir, "XDG_CONFIG_HOME="+dir, "XDG_CACHE_HOME="+dir, "MYGO_AUTOMATION="+socket, "MYGO_AUTOMATION_SESSION=mailvell-test")
	desktop := exec.CommandContext(ctx, exe, "--mailvell-test-desktop", dir)
	desktop.Dir, desktop.Env = dir, env
	desktop.Stderr = os.Stderr
	if err := desktop.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { desktop.Process.Kill(); desktop.Wait() }()
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, cli, args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	wait := func(want string, args ...string) string {
		t.Helper()
		for {
			out, err := run(args...)
			if err == nil && strings.Contains(out, want) {
				return out
			}
			select {
			case <-ctx.Done():
				t.Fatalf("waiting for %q: %v %s", want, err, out)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	wait("Mailvell", "open", "--socket", socket)
	screen := wait("欢迎使用 Mailvell", "snapshot")
	ref := regexp.MustCompile(`(@e[0-9]+) \[button\] "添加邮箱"`).FindStringSubmatch(screen)
	if ref == nil {
		t.Fatal("missing add mailbox action", screen)
	}
	if out, err := run("press", ref[1]); err != nil {
		t.Fatal(err, out)
	}
	windows := wait("Mailvell 账号管理", "windows")
	id := regexp.MustCompile(`(w[0-9]+) \[content\] "Mailvell 账号管理"`).FindStringSubmatch(windows)
	if id == nil {
		t.Fatal(windows)
	}
	form := wait("新邮箱", "snapshot", "--window", id[1])
	for _, label := range []string{"Google", "Outlook.com", "Microsoft 365", "手动设置"} {
		if !strings.Contains(form, label) {
			t.Errorf("missing %s", label)
		}
	}
}
