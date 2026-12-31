// Package e2e exercises the native desktop entry point in an isolated process.
// The automation plugin is linked into this test executable only.
package e2e_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"
	"github.com/weilence/mailvell/internal/app"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/zalando/go-keyring"
)

func TestMain(m *testing.M) {
	if len(os.Args) >= 3 && os.Args[1] == "--mailvell-test-desktop" {
		root := os.Args[2]
		config, err := mailcore.DefaultConfigDir()
		cache, cacheErr := storage.DefaultDir()
		// Fail closed if the OS ignored the isolated profile. Never launch with
		// existing accounts or use the desktop user's system keyring.
		for _, path := range []string{config, cache} {
			rel, e := filepath.Rel(root, path)
			if err != nil || cacheErr != nil || e != nil || !filepath.IsLocal(rel) {
				panic("desktop fixture is not isolated")
			}
			if entries, e := os.ReadDir(path); len(entries) > 0 || (e != nil && !os.IsNotExist(e)) {
				panic("desktop fixture must start empty")
			}
		}
		keyring.MockInit()
		if os.Getenv("MAILVELL_TEST_NO_KEYRING") == "1" {
			keyring.MockInitWithError(errors.New("unavailable"))
			// Only the child relaunched by MyGo sees a recovered credential service.
			os.Setenv("MAILVELL_TEST_NO_KEYRING", "restarted")
		} else if os.Getenv("MAILVELL_TEST_NO_KEYRING") == "restarted" {
			time.AfterFunc(20*time.Second, func() { os.Exit(1) })
			mygo.App.WhenReady(func() {
				go func() {
					for {
						if _, err := os.Stat(filepath.Join(root, "stop")); err == nil {
							mygo.App.Quit()
							return
						}
						time.Sleep(50 * time.Millisecond)
					}
				}()
			})
			defer os.WriteFile(filepath.Join(root, "stopped"), nil, 0600)
		}
		app.Run()
		return
	}
	os.Exit(m.Run())
}

func TestFirstLaunch(t *testing.T)                    { testDesktop(t, false) }
func TestPlainStartAndEncryptionRestart(t *testing.T) { testDesktop(t, true) }
func testDesktop(t *testing.T, migrate bool) {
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
	// Keep the two XDG roots distinct on case-sensitive filesystems. The
	// application directory names differ only in case (mailvell and Mailvell).
	env := append(os.Environ(), "MAILVELL_STORAGE_MODE=", "HOME="+dir, "USERPROFILE="+dir, "APPDATA="+dir, "LOCALAPPDATA="+dir, "XDG_CONFIG_HOME="+filepath.Join(dir, "config"), "XDG_CACHE_HOME="+filepath.Join(dir, "cache"), "MYGO_AUTOMATION="+socket, "MYGO_AUTOMATION_SESSION=mailvell-test")
	if migrate {
		env = append(env, "MAILVELL_TEST_NO_KEYRING=1")
	}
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
	if migrate {
		press := func(label string, opts ...string) {
			t.Helper()
			snap := wait(label, append([]string{"snapshot"}, opts...)...)
			ref := regexp.MustCompile(`(@e[0-9]+) \[button\] "` + label + `"`).FindStringSubmatch(snap)
			if ref == nil {
				t.Fatal(label, snap)
			}
			if out, err := run("press", ref[1]); err != nil {
				t.Fatal(err, out)
			}
		}
		press("使用明文存储")
		press("确认使用明文")
		wait("明文模式", "snapshot")
		press("设置")
		windows := wait("Mailvell 设置", "windows")
		id := regexp.MustCompile(`(w[0-9]+) \[content\] "Mailvell 设置"`).FindStringSubmatch(windows)
		if id == nil {
			t.Fatal(windows)
		}
		press("存储与缓存", "--window", id[1])
		press("开启加密", "--window", id[1])
		press("确认并重启", "--window", id[1])
		if err := desktop.Wait(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = os.WriteFile(filepath.Join(dir, "stop"), nil, 0600)
			for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
				if _, err := os.Stat(filepath.Join(dir, "stopped")); err == nil {
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			t.Error("restarted process failed to shut down")
		}()
		wait("Mailvell", "open", "--socket", socket)
		screen := wait("欢迎使用 Mailvell", "snapshot")
		if strings.Contains(screen, "明文模式") {
			t.Fatal("still plaintext after restart")
		}
		press("设置")
		windows = wait("Mailvell 设置", "windows")
		id = regexp.MustCompile(`(w[0-9]+) \[content\] "Mailvell 设置"`).FindStringSubmatch(windows)
		if id == nil {
			t.Fatal(windows)
		}
		press("存储与缓存", "--window", id[1])
		wait("本地数据已加密", "snapshot", "--window", id[1])
		return
	}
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
