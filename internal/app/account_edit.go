package app

import (
	"context"
	"errors"

	acct "github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	view "github.com/weilence/mailvell/internal/ui"
)

// newAccount opens account management with a new draft row selected on the
// left and its editable form on the right.
func (a *app) newAccount() {
	if a.Locked.Peek() {
		return
	}
	a.SuggestRecovery.Set(false)
	a.openAccounts("")
	if a.accountsOpen() {
		a.StartNewAccount()
	}
}

// saveAccount persists the inline account editor. A new account entered
// through the quick preset path verifies IMAP and SMTP before saving; manual
// new accounts and saved-account edits use the ordinary account store.
func (a *app) saveAccount(sub view.AccountSubmission, onSaved func()) {
	ed := sub.Editor
	if ed == nil || a.Locked.Peek() {
		return
	}
	cfg := *a.Config.Peek()
	ed.Error.Set("")
	if sub.Provider != "" {
		item := acct.Account{Name: sub.Name, Email: sub.Email}
		if sub.ID != "" {
			old, ok := cfg.AccountByID(sub.ID)
			if !ok || (old.Grant.Provider != sub.Provider && old.UpgradeProvider() != sub.Provider) {
				ed.Error.Set("请选择已授权的邮箱")
				return
			}
			item = old
			if sub.RefreshOnly {
				if old.Grant.ID == "" || old.Protocol() != sub.Protocol {
					ed.Error.Set("请先保存连接方式")
					return
				}
			} else {
				if sub.Email != old.Email || sub.IMAPPassword != "" || sub.SMTPPassword != "" {
					ed.Error.Set("请先保存或重置邮箱地址和密码修改")
					return
				}
				item.Name = sub.Name
				if sub.Protocol == acct.IMAP {
					item.SentFolder = sub.SentFolder
					item.ServerSaves = sub.ServerSaves
				}
			}
		}
		client, store, provider, protocol := a.client, a.store, sub.Provider, sub.Protocol
		switching := item.ID != "" && protocol != item.Protocol()
		if switching {
			for _, c := range a.composers {
				if c.Sending.Peek() {
					if account, _, ok := c.senderSelection(); ok && account.ID == item.ID {
						ed.Error.Set("请等待此邮箱发送完成，再切换连接方式")
						return
					}
				}
			}
			a.switchingAccount = item.ID
		}
		archives, disk, openBrowser := a.delivery, a.disk, a.openBrowser
		a.Authorizing.Set(true)
		a.runForm("浏览器授权", ed.Error, func(ctx context.Context) (func(), error) {
			if switching {
				if archives.HasPendingFor(item.ID) {
					return nil, errors.New("请先完成此邮箱的待归档任务，再切换连接方式")
				}
				if disk != nil {
					pending, err := disk.HasPendingWork(ctx, item)
					if err != nil {
						return nil, errors.New("无法检查待同步和待归档任务，请稍后重试")
					}
					if pending {
						return nil, errors.New("请先处理此邮箱的待同步、失败或待归档任务，再切换连接方式")
					}
					if err := disk.RememberScope(ctx, item); err != nil {
						return nil, err
					}
				}
			}

			next, err := client.AuthorizeMailbox(ctx, store, cfg, item, provider, protocol, openBrowser)
			var warning *mc.CleanupError
			if errors.As(err, &warning) {
				err = nil
			}
			return func() {
				if onSaved != nil {
					onSaved()
				}
				if item.ID != "" && !sub.RefreshOnly {
					delete(a.AccountEditors, item.ID)
				}
				a.updateConfig(next)
				if item.ID == "" {
					a.addedAccount(next, warning)
					return
				}
				saved, _ := next.AccountByID(item.ID)
				a.ExpiredGrants.Delete(item.Grant.ID)
				a.applyAccountEdit(cfg, saved, warning)
				if box := a.Box.Peek(); box.Account.ID == saved.ID && a.syncs != nil {
					a.syncs.SetSelected(saved.ID, box.Folder)
					a.requestFolderSync(saved, box.Folder, true)
				}
			}, err
		})
		return
	}
	if sub.ID == "" && sub.QuickPreset {
		email, name, secret := sub.Email, sub.Name, sub.PresetSecret
		a.runForm("验证邮箱", ed.Error, func(ctx context.Context) (func(), error) {
			next, err := a.store.AddPreset(ctx, cfg, email, name, secret, a.client.VerifyPreset)
			return func() {
				if onSaved != nil {
					onSaved()
				}
				a.updateConfig(next)
				a.addedAccount(next, nil)
			}, err
		})
		return
	}
	item := acct.Account{
		ID: sub.ID, Name: sub.Name, Email: sub.Email,
		Incoming: sub.Incoming, Outgoing: sub.Outgoing,
		SentFolder: sub.SentFolder, ServerSaves: sub.ServerSaves,
	}
	if old, ok := cfg.AccountByID(sub.ID); ok {
		// Preserve per-account cache settings and credential references that
		// this basic-information and server form does not edit.
		item = old
		item.Name = sub.Name
		item.Email = sub.Email
		if old.Protocol() == acct.IMAP {
			item.Incoming = sub.Incoming
			item.Outgoing = sub.Outgoing
			item.SentFolder = sub.SentFolder
			item.ServerSaves = sub.ServerSaves
		} else {
			item.Incoming = acct.Endpoint{}
			item.Outgoing = acct.Endpoint{}
			item.ServerSaves = true
			item.SentFolder = ""
		}
	}
	disk := a.disk
	a.runForm("保存账号", ed.Error, func(ctx context.Context) (func(), error) {
		if old, ok := cfg.AccountByID(item.ID); ok && disk != nil && !storage.SameSentMailbox(old, item) {
			if err := disk.RememberScope(ctx, old); err != nil {
				return nil, err
			}
		}
		next, err := a.store.PutAccount(cfg, item, sub.IMAPPassword, sub.SMTPPassword)
		var warning *mc.CleanupError
		if errors.As(err, &warning) {
			err = nil
		}
		return func() {
			if onSaved != nil {
				onSaved()
			}
			if sub.ID != "" {
				delete(a.AccountEditors, sub.ID)
			}
			a.updateConfig(next)
			if sub.ID == "" {
				a.addedAccount(next, warning)
			} else {
				saved, _ := next.AccountByID(item.ID)
				a.applyAccountEdit(cfg, saved, warning)
			}
		}, err
	})
}

// applyAccountEdit keeps the open mailbox, search and selection when the
// cache scope did not change. A changed server or login invalidates that
// account's snapshots and reloads its current folder because old messages no
// longer belong to it.
func (a *app) applyAccountEdit(oldCfg mc.Config, item acct.Account, warning *mc.CleanupError) {
	old, had := oldCfg.AccountByID(item.ID)
	scopeChanged := !had || storage.Scope(old) != storage.Scope(item)
	a.SettingsID.Set(item.ID)
	if scopeChanged {
		for key := range a.cache {
			if key[0] == item.ID {
				delete(a.cache, key)
			}
		}
		delete(a.directories, item.ID)
		if b := a.Box.Peek(); b.Account.ID == item.ID {
			folder := b.Folder
			if folder == "" || old.Protocol() != item.Protocol() {
				folder = "INBOX"
			}
			a.open(item, folder)
		}
	} else {
		b := *a.Box.Peek()
		if b.Account.ID == item.ID {
			b.Account = item
			a.Box.Set(&b)
		}
		for key, cached := range a.cache {
			if key[0] == item.ID && cached != nil {
				copyBox := *cached
				copyBox.Account = item
				a.cache[key] = &copyBox
			}
		}
	}
	if warning != nil {
		a.setStatus(statusPlain, warning.Error())
	}
}

// addedAccount selects a saved new account. The existing mailbox, folder,
// selection and scroll context stay untouched; only a first-run window with
// no account opens the newly added account.
func (a *app) addedAccount(next mc.Config, warning *mc.CleanupError) {
	a.refreshDraftSenders()
	newAccount := next.Accounts[len(next.Accounts)-1]
	a.SettingsID.Set(newAccount.ID)
	if a.Box.Peek().Account.ID == "" {
		a.open(newAccount, "INBOX")
	}
	if warning != nil {
		a.setStatus(statusPlain, warning.Error())
	}
}

// saveIdentity persists an inline sender-identity editor. The identity keeps
// its mailbox ownership and ID when edited; the account-management pane
// returns to the account detail through the UI completion callback.
func (a *app) saveIdentity(sub view.IdentitySubmission, onSaved func()) {
	ed := sub.Editor
	if ed == nil || a.Locked.Peek() {
		return
	}
	cfg := *a.Config.Peek()
	ed.Error.Set("")
	a.runForm("保存发件身份", ed.Error, func(ctx context.Context) (func(), error) {
		next, err := a.store.PutIdentity(cfg, acct.Identity{
			ID: sub.ID, AccountID: sub.AccountID, Name: sub.Name, Email: sub.Email,
			Outgoing: sub.Outgoing, SentFolder: sub.SentFolder, ServerSaves: sub.ServerSaves,
		}, sub.SMTPPassword)
		var warning *mc.CleanupError
		if errors.As(err, &warning) {
			err = nil
		}
		return func() {
			a.updateConfig(next)
			a.SettingsID.Set(sub.AccountID)
			if onSaved != nil {
				onSaved()
			}
			if warning != nil {
				a.setStatus(statusPlain, warning.Error())
			}
		}, err
	})
}

func (a *app) cancelAuthorization() {
	if a.Authorizing.Peek() && a.cancel != nil {
		a.cancel()
	}
}

func (a *app) deleteAccount(ed *view.AccountEditor, forget bool) {
	if ed == nil || a.Locked.Peek() {
		return
	}
	cfg := *a.Config.Peek()
	ac, ok := cfg.AccountByID(ed.ID)
	if !ok {
		return
	}
	for _, c := range a.composers {
		if sender, _, ok := c.senderSelection(); ok && sender.ID == ac.ID && c.Sending.Peek() {
			ed.Error.Set("请等待此邮箱发送完成，再删除账号")
			return
		}
	}
	a.switchingAccount = ac.ID
	ed.Error.Set("")
	disk, archives, store, manager, syncs := a.disk, a.delivery, a.store, a.client.OAuth, a.syncs
	a.runForm("删除账号", ed.Error, func(ctx context.Context) (func(), error) {
		pending := archives.HasPendingFor(ac.ID)
		if !pending && disk != nil {
			var err error
			pending, err = disk.HasPendingWork(ctx, ac)
			if err != nil {
				return nil, errors.New("无法检查待同步和待归档任务，请稍后重试")
			}
		}
		if pending {
			return nil, errors.New("请先处理此邮箱的待同步、失败或待归档任务，再删除账号")
		}
		var next mc.Config
		var warning *mc.CleanupError
		save := func() error {
			var err error
			next, err = store.RemoveAccount(cfg, ac.ID, forget)
			if errors.As(err, &warning) {
				return nil
			}
			return err
		}
		var err error
		if ac.Grant.ID != "" && manager != nil {
			err = manager.Remove(ctx, ac.Grant, save)
		} else {
			err = save()
		}
		if err != nil {
			return nil, err
		}
		// Stop background writes before dropping the mailbox index.
		syncs.UpdateConfig(next)
		var cleanup error
		if disk != nil {
			cleanup = disk.DeleteAccountCache(ctx, ac)
		}
		return func() {
			a.updateConfig(next)
			a.refreshDraftSenders()
			delete(a.AccountEditors, ac.ID)
			for k, e := range a.IdentityEditors {
				if e.AccountID == ac.ID {
					delete(a.IdentityEditors, k)
				}
			}
			if ac.Grant.ID != "" {
				a.ExpiredGrants.Delete(ac.Grant.ID)
			}
			for k := range a.cache {
				if k[0] == ac.ID {
					delete(a.cache, k)
				}
			}
			delete(a.directories, ac.ID)
			delete(a.Expanded, ac.ID)
			if a.Box.Peek().Account.ID == ac.ID {
				if len(next.Accounts) > 0 {
					a.open(next.Accounts[0], "INBOX")
				} else {
					a.open(acct.Account{}, "")
				}
			}
			a.SettingsID.Set(a.Box.Peek().Account.ID)
			msg := "账号已删除"
			if warning != nil {
				msg += "，旧凭证清理失败"
			}
			if cleanup != nil {
				msg += "，本地邮件缓存清理失败"
			}
			a.setStatus(statusPlain, msg)
		}, nil
	})
}
