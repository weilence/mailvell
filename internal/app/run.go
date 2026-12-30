package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	"github.com/gofrs/flock"
	"github.com/weilence/mailvell/internal/mail"
	mailhtml "github.com/weilence/mailvell/internal/mail/html"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/profile"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
	"github.com/weilence/mailvell/internal/vault"
)

type startupData struct {
	backupDir       string
	profile         profile.Profile
	store           mc.Store
	cfg             mc.Config
	disk            *storage.Cache
	folders         map[string][]mail.Folder
	pending         []storage.Pending
	layout, session []byte
}

const verifySwitch = "--mailvell-verify-switch"

var errRequest = errors.New("加密切换请求未能保存，仍使用原存储模式。请检查磁盘空间和配置目录权限，点击重试打开原数据。")

// A command-line flag is only a receipt check. Only an authenticated request
// from the unlocked profile can authorize decryption.
func (a *app) restartForMigration() {
	a.switchMode = true
	mygo.App.Relaunch(append(os.Args[1:], verifySwitch)...)
}

var errBusy = errors.New("已有 Mailvell 实例正在使用本地数据，请先退出其他实例")
var errMigration = errors.New("正在准备迁移本地数据")
var errDatabase = errors.New("无法打开邮件数据库，请检查存储空间、文件权限和数据库完整性")
var errConfig = errors.New("无法读取账户配置，请检查文件权限或恢复原始配置")

type launcher struct {
	root                   profile.Profile
	session                *profile.Session
	lock                   *flock.Flock
	verify                 bool
	initialMode            string
	restoreFrom, backupDir string
}

func (l *launcher) open(action startupAction, progress func(int, int)) (*startupData, error) {
	if l.root.Config == "" {
		p, err := profile.Default()
		if err != nil {
			return nil, err
		}
		l.root = p
	}
	if l.lock == nil {
		dir := filepath.Dir(l.root.Config)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		lock := l.root.DesktopLock()
		ok, err := lock.TryLock()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errBusy
		}
		l.lock = lock
	}
	if l.session != nil {
		if err := l.session.Close(); err != nil {
			return nil, err
		}
		l.session = nil
	}
	// A long-running reader can defer routine startup maintenance. Never
	// skip a requested mode change, first initialization or recovery.
	maintenanceErr := l.maintain(action, progress)
	if maintenanceErr != nil && (!errors.Is(maintenanceErr, profile.ErrBusy) || l.verify || action != retryStartup) {
		return nil, maintenanceErr
	}
	session, err := l.root.OpenExisting()
	if err != nil && maintenanceErr != nil {
		return nil, maintenanceErr
	}
	if err != nil {
		return nil, err
	}
	data, err := loadStartup(session.Profile, session.Keys)
	if err != nil {
		session.Close()
		return nil, err
	}
	data.backupDir, l.backupDir = l.backupDir, ""
	l.session = session
	return data, nil
}

func (l *launcher) close() {
	if l.session != nil {
		l.session.Close()
		l.session = nil
	}
	if l.lock != nil {
		l.lock.Unlock()
		l.lock = nil
	}
}

// No database handle survives the handoff from exclusive maintenance to
// shared access. A new session resolves the active profile again.
func (l *launcher) maintain(action startupAction, progress func(int, int)) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	lock, err := l.root.Exclusive(ctx)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	return l.prepare(action, progress)
}

func (l *launcher) prepare(action startupAction, progress func(int, int)) error {
	p, err := l.root.Active()
	if err != nil {
		return err
	}
	if action == newEncryptedProfile || action == restoreProfile {
		if action == restoreProfile && l.restoreFrom == "" {
			return errors.New("未选择备份目录")
		}
		source := ""
		if action == restoreProfile {
			source = l.restoreFrom
		}
		archive, e := p.RecoverLocked(source)
		if e != nil {
			return fmt.Errorf("%w：%v", errRecovery, e)
		}
		l.backupDir = archive
		l.verify = false
		action = retryStartup
	}
	// An environment setting may initialize a new profile, never convert an existing one.
	if l.initialMode != "" && !p.Plain() && p.Empty() && p.Other().Empty() {
		if _, e := os.Stat(p.ModePath()); errors.Is(e, os.ErrNotExist) {
			switch l.initialMode {
			case "plain":
				action = choosePlain
			case "encrypted":
			default:
				return errors.New("MAILVELL_STORAGE_MODE 只支持 plain 或 encrypted")
			}
		}
	}
	if action == choosePlain {
		if p.Plain() || !p.Empty() || !p.Other().Empty() {
			return vault.ErrLocked
		}
		p = p.Other()
		if err = p.SelectMode(); err != nil {
			return err
		}
	}
	keys, err := p.Keys()
	if err != nil {
		return err
	}
	id, err := p.Pending(keys)
	if err != nil {
		return err
	}
	if l.verify {
		l.verify = false
		if id == "" {
			return errRequest
		}
	}
	if id != "" {
		switch action {
		case cancelMigration:
			if err = p.Cancel(id); err != nil {
				return err
			}
		case migrateProfile:
			if err = p.Migrate(keys, id, progress); err != nil {
				return &migrationFailure{err}
			}
			return l.prepare(retryStartup, progress)
		default:
			return errMigration
		}
	}
	cfg, err := p.Store(keys).Load()
	if err != nil {
		return errConfig
	}
	disk, err := storage.OpenCurrent(p.Cache, keys)
	if err != nil {
		return errDatabase
	}
	defer disk.Close()
	disk.SetCacheLimits(cacheLimits(cfg))
	if err = disk.Trim(context.Background()); err != nil {
		log.Print("无法清理邮件缓存")
	}
	return p.Finish(keys)
}

func loadStartup(p profile.Profile, keys *vault.Keys) (*startupData, error) {
	st := p.Store(keys)
	cfg, err := st.Load()
	if err != nil {
		return nil, errConfig
	}
	disk, err := storage.OpenExisting(p.Cache, keys, false)
	if err != nil {
		return nil, errDatabase
	}
	d := &startupData{profile: p, store: st, cfg: cfg, disk: disk, folders: make(map[string][]mail.Folder)}
	ctx := context.Background()
	disk.SetCacheLimits(cacheLimits(cfg))
	for _, ac := range cfg.Accounts {
		if folders, e := disk.Folders(ctx, ac); e == nil {
			d.folders[ac.ID] = folders
		}
	}
	d.pending, err = disk.PendingSent(ctx, cfg)
	if err != nil {
		disk.Close()
		return nil, errDatabase
	}
	d.layout, _ = keys.ReadFile(filepath.Join(p.Config, "layout.json"))
	d.session, _ = keys.ReadFile(filepath.Join(p.Config, "session.json"))
	return d, nil
}

func (d *startupData) launch() *app {
	a := newApplication(d.store, d.cfg, mailhtml.NewView)
	a.applyLayout(d.layout)
	mygo.Theme.SetSource(view.ThemeSource(a.Appearance.Peek()))
	a.disk = d.disk
	a.client.IDs = d.disk
	a.directories = d.folders
	b := *a.Box.Peek()
	b.Folders = d.folders[b.Account.ID]
	a.Box.Set(&b)
	a.delivery.RestoreItems(d.pending)
	a.syncArchivePending()
	a.startSession(d.session)
	a.installMenu()
	a.openMainWindow()
	return a
}

func (a *app) shutdown() {
	a.stopSync()
	a.stopQueue()
	a.stopDrafts()
	if err := a.saveLayout(); err != nil {
		log.Print("无法保存窗口布局")
	}
	a.sessions.close()
	a.stopWarming()
	a.warmReads.Wait()
	a.imageWrites.Wait()
	a.disk.Close()
}

// Run holds the desktop instance lock through shutdown. MyGo spawns a replacement
// immediately after OnQuit, before App.Run returns.
func Run() {
	l := &launcher{initialMode: os.Getenv("MAILVELL_STORAGE_MODE")}
	if n := len(os.Args); n > 1 && os.Args[n-1] == verifySwitch {
		l.verify = true
		os.Args = os.Args[:n-1]
	}
	data, err := l.open(retryStartup, nil)
	var current *app
	mygo.App.WhenReady(func() {
		if err == nil {
			current = data.launch()
			return
		}
		showStartup(l, err, func(d *startupData) { current = d.launch() })
	})
	mygo.App.OnQuitCanceled(func() {
		if current != nil {
			current.switchMode = false
		}
	})
	mygo.App.OnQuit(func() {
		if current != nil {
			current.shutdown()
			if current.switchMode {
				if l.session.Request(current.store.Keys) != nil {
					log.Print("无法保存加密切换请求")
				}
			}
		}
		l.close()
	})
	if err = mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
