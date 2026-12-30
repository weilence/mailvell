package profile

import (
	"errors"

	mc "github.com/weilence/mailvell/internal/mailcore"
)

// copyCredentials operates on the newly copied configuration while both
// profiles are offline. Fresh keyring references prevent a writable plaintext
// profile from overwriting a credential belonging to another account.
func copyCredentials(src, dst mc.Store, staged *[]string) error {
	cfg, err := dst.Load()
	if err != nil {
		return err
	}
	encrypt := !dst.Keys.IsPlain()
	transfer := func(old, next string) error {
		value, e := src.Secrets.Get(old)
		if e != nil {
			if src.Keys.IsPlain() {
				return e
			}
			return errors.New("无法读取原登录凭证，请解锁系统钥匙串或重新登录")
		}
		if value == "" {
			return errors.New("缺少登录凭证，请先重新登录或补全凭证文件")
		}
		if encrypt {
			*staged = append(*staged, next)
		}
		// Preserve literal passwords even when they happen to start with env:.
		if e = dst.Secrets.Set(next, value); e != nil {
			return errors.New("无法写入目标登录凭证")
		}
		if got, e := dst.Secrets.Get(next); e != nil || got != value {
			return errors.New("目标登录凭证校验失败")
		}
		return nil
	}
	for i, old := range cfg.Accounts {
		a := &cfg.Accounts[i]
		if old.Grant.ID != "" {
			if encrypt {
				a.Grant.ID = mc.NewID()
			}
			if err = transfer(old.Grant.Key(), a.Grant.Key()); err != nil {
				return err
			}
			continue
		}
		if encrypt {
			a.IMAPCredential = mc.NewID()
			a.SMTPCredential = mc.NewID()
		}
		if err = transfer(old.SecretKey(), a.SecretKey()); err != nil {
			return err
		}
		if err = transfer(old.DefaultSender().SecretKey(), a.DefaultSender().SecretKey()); err != nil {
			return err
		}
	}
	for i, old := range cfg.Identities {
		if encrypt {
			cfg.Identities[i].Credential = mc.NewID()
		}
		if err = transfer(old.SecretKey(), cfg.Identities[i].SecretKey()); err != nil {
			return err
		}
	}
	if encrypt && len(*staged) > 0 {
		if err = dst.Save(cfg); err != nil {
			return err
		}
		_, err = dst.Load()
	}
	return err
}
