package app

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/gofrs/flock"
	"github.com/weilence/mailvell/internal/mail"
	mailhtml "github.com/weilence/mailvell/internal/mail/html"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
	"github.com/weilence/mailvell/internal/vault"
)

type startupData struct {
	profile         profile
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
	root        profile
	lock        *flock.Flock
	verify      bool
	initialMode string
}

func (l *launcher) open(action startupAction, progress func(int, int)) (*startupData, error) {
	if l.root.config == "" {
		p, err := defaultProfile()
		if err != nil {
			return nil, err
		}
		l.root = p
	}
	if l.lock == nil {
		dir := filepath.Dir(l.root.config)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		lock := flock.New(filepath.Join(dir, "storage.lock"))
		ok, err := lock.TryLock()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errBusy
		}
		l.lock = lock
	}
	p, err := l.root.active()
	if err != nil {
		return nil, err
	}
	// An environment setting may initialize a new profile, never convert an existing one.
	if l.initialMode != "" && !p.plain() && p.empty() && p.other().empty() {
		if _, e := os.Stat(p.modePath()); errors.Is(e, os.ErrNotExist) {
			switch l.initialMode {
			case "plain":
				action = choosePlain
			case "encrypted":
			default:
				return nil, errors.New("MAILVELL_STORAGE_MODE 只支持 plain 或 encrypted")
			}
		}
	}
	if action == choosePlain {
		if p.plain() || !p.empty() || !p.other().empty() {
			return nil, vault.ErrLocked
		}
		p = p.other()
		if err = p.selectMode(); err != nil {
			return nil, err
		}
	}
	keys, err := p.keys()
	if err != nil {
		return nil, err
	}
	id, err := p.pending(keys)
	if err != nil {
		return nil, err
	}
	if l.verify {
		l.verify = false
		if id == "" {
			return nil, errRequest
		}
	}
	if id != "" {
		switch action {
		case cancelMigration:
			if err = p.cancel(id); err != nil {
				return nil, err
			}
		case migrateProfile:
			if err = p.migrate(keys, id, progress); err != nil {
				return nil, &migrationFailure{err}
			}
			return l.open(retryStartup, progress)
		default:
			return nil, errMigration
		}
	}
	st := p.store(keys)
	cfg, err := st.Load()
	if err != nil {
		return nil, errConfig
	}
	disk, err := storage.OpenCurrent(p.cache, keys)
	if err != nil {
		return nil, errDatabase
	}
	d := &startupData{profile: p, store: st, cfg: cfg, disk: disk, folders: make(map[string][]mail.Folder)}
	ctx := context.Background()
	disk.SetCacheLimits(cacheLimits(cfg))
	if err = disk.Trim(ctx); err != nil {
		log.Print("无法清理邮件缓存")
	}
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
	if err = p.finish(keys); err != nil {
		disk.Close()
		return nil, err
	}
	d.layout, _ = keys.ReadFile(filepath.Join(p.config, "layout.json"))
	d.session, _ = keys.ReadFile(filepath.Join(p.config, "session.json"))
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

// Run keeps exclusive ownership through shutdown. MyGo spawns a replacement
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
				p := profile{config: filepath.Dir(current.store.Path)}
				if p.request(current.store.Keys) != nil {
					log.Print("无法保存加密切换请求")
				}
			}
		}
		if l.lock != nil {
			l.lock.Unlock()
		}
	})
	if err = mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
