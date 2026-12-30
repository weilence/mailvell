package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/account"
	mc "github.com/weilence/mailvell/internal/mailcore"
	view "github.com/weilence/mailvell/internal/ui"
)

func (a *app) suggestRecovery() {
	st, cfg := a.store, *a.Config.Peek()
	if st.Path == "" || st.Keys == nil || st.Keys.IsPlain() || len(cfg.Accounts) != 0 {
		return
	}
	c := ui.Current()
	go func() {
		marker := filepath.Join(filepath.Dir(st.Path), "discovery-seen")
		f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return
		}
		f.Close()
		items, err := st.Discover(cfg)
		if err != nil || len(items) == 0 {
			return
		}
		c.Post(func() {
			if len(a.Config.Peek().Accounts) == 0 && !a.accountsOpen() {
				a.SuggestRecovery.Set(true)
			}
		})
	}()
}

func (a *app) discoverAccounts() {
	if a.Locked.Peek() {
		return
	}
	a.SuggestRecovery.Set(false)
	if !a.accountsOpen() {
		a.openAccounts("")
		if !a.accountsOpen() {
			return
		}
	}
	a.LeaveIdentityEdit()
	st, cfg := a.store, *a.Config.Peek()
	page := &view.Recovery{Message: "正在查找…"}
	a.Recovery.Set(page)
	a.SettingsID.Set(view.RecoveryID)
	a.runForm("查找已保存的邮箱", nil, func(ctx context.Context) (func(), error) {
		items, err := st.Discover(cfg)
		next := &view.Recovery{Items: items}
		if err != nil {
			next.Message = "暂时无法查找，请检查系统凭证服务或应用权限。也可以手动添加或导入加密配置。"
		} else if len(items) == 0 {
			next.Message = "没有可添加的邮箱"
		}
		return func() {
			if a.Recovery.Peek() == page {
				a.Recovery.Set(next)
			}
		}, nil
	})
}

func (a *app) transferAccounts(export bool, password, confirm string) {
	page := a.Recovery.Peek()
	st, cfg := a.store, *a.Config.Peek()
	show := func(next *view.Recovery) {
		if a.Recovery.Peek() == page {
			a.Recovery.Set(next)
		}
	}
	if password == "" || export && (confirm != password || len([]rune(strings.TrimSpace(password))) < 12) {
		show(&view.Recovery{File: true, Message: "请输入迁移密码。导出时请两次输入相同的密码，至少 12 个字符。"})
		return
	}
	a.runForm("加密配置迁移", nil, func(ctx context.Context) (func(), error) {
		next := &view.Recovery{File: true}
		var err error
		if export {
			var path string
			path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "导出加密配置", DefaultPath: "Mailvell.mvaccounts"})
			if path != "" && err == nil {
				err = st.ExportAccounts(cfg, path, password)
				next.Message = "已导出加密配置，请妥善保管文件和迁移密码。"
			}
		} else {
			var paths []string
			paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择加密配置"})
			if len(paths) > 0 && err == nil {
				next.Transfer, err = mc.ReadTransfer(paths[0], password)
				if err == nil {
					next.Items = next.Transfer.Candidates(cfg)
					next.Message = "请核对服务器后选择要导入的邮箱。"
					if len(next.Items) == 0 {
						next.Message = "没有可添加的邮箱"
						next.Transfer = nil
					}
				}
			}
		}
		if err != nil {
			next.Message = err.Error()
		}
		return func() { show(next) }, nil
	})
}

func (a *app) restoreAccounts(page *view.Recovery, selected []account.Account) {
	st, cfg, verify := a.store, *a.Config.Peek(), a.client.VerifyPasswords
	a.runForm("添加所选邮箱", nil, func(ctx context.Context) (func(), error) {
		next := cfg
		var results []string
		for _, ac := range selected {
			if ctx.Err() != nil {
				results = append(results, "操作已停止，未添加的邮箱可以重试")
				break
			}
			var updated mc.Config
			var err error
			if page.Transfer != nil {
				updated, err = page.Transfer.Import(st, next, ac)
			} else {
				updated, err = st.Restore(ctx, next, ac, verify)
			}
			if err != nil {
				results = append(results, ac.Email+" · 添加失败，请重试或手动添加")
				continue
			}
			next = updated
			results = append(results, ac.Email+" · 已添加")
		}
		result := &view.Recovery{File: page.File, Transfer: page.Transfer, Message: strings.Join(results, "\n")}
		for _, ac := range page.Items {
			if !hasMailbox(next, ac.Email) {
				result.Items = append(result.Items, ac)
			}
		}
		if len(result.Items) == 0 {
			result.Transfer = nil
		}
		return func() {
			if len(next.Accounts) > len(cfg.Accounts) {
				a.updateConfig(next)
				a.refreshDraftSenders()
				if a.Box.Peek().Account.ID == "" {
					a.open(next.Accounts[len(cfg.Accounts)], "INBOX")
				}
			}
			if a.Recovery.Peek() == page {
				a.Recovery.Set(result)
			}
		}, nil
	})
}

func hasMailbox(c mc.Config, email string) bool {
	for _, a := range c.Accounts {
		if strings.EqualFold(a.Email, email) {
			return true
		}
	}
	return false
}
