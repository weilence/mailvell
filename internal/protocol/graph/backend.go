package graph

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/account/oauth"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/protocol"
)

const root = "https://graph.microsoft.com/v1.0/"
const generation = 1

var errDeltaExpired = errors.New("Microsoft Graph 同步进度已过期")

type backend struct {
	client  protocol.Connection
	account account.Account
}

func New(c protocol.Connection, a account.Account) protocol.Backend { return &backend{c, a} }

func (b *backend) Open(ctx context.Context) (protocol.MailboxSession, error) {
	if b.client.IDs == nil || b.account.Protocol() != account.Graph {
		return nil, protocol.ErrInvalidTarget
	}
	return b, ctx.Err()
}

func (*backend) Close() error { return nil }

func Verify(ctx context.Context, email, token string) error {
	var profile struct{ Mail, UserPrincipalName string }
	if err := request(ctx, token, "GET", "me?$select=mail,userPrincipalName", nil, &profile); err != nil {
		return err
	}
	if !strings.EqualFold(email, profile.Mail) && !(profile.Mail == "" && strings.EqualFold(email, profile.UserPrincipalName)) {
		return errors.New("Microsoft 主邮箱地址与填写的邮箱不一致，请选择对应账号")
	}
	var inbox struct{ ID string }
	if err := request(ctx, token, "GET", "me/mailFolders/inbox?$select=id", nil, &inbox); err != nil {
		return err
	}
	if inbox.ID == "" {
		return errors.New("Microsoft Graph 未返回收件箱")
	}
	return nil
}

func (b *backend) call(ctx context.Context, method, path string, in, out any) error {
	if b.account.Protocol() != account.Graph || !b.account.Grant.Provider.Supports(account.Graph) {
		return protocol.ErrInvalidTarget
	}
	token, err := b.client.OAuth.Access(ctx, b.account.Grant)
	if err != nil {
		return err
	}
	return request(ctx, token, method, path, in, out)
}

// Only Graph v1.0 links may receive a bearer token, including continuation URLs.
func request(ctx context.Context, token, method, path string, in, out any) error {
	if !strings.HasPrefix(path, root) {
		path = root + path
	}
	u, err := url.Parse(path)
	if err != nil || u.Host != "graph.microsoft.com" || u.Scheme != "https" || u.User != nil {
		return protocol.ErrInvalidTarget
	}
	var body []byte
	typ := "application/json"
	if raw, ok := in.([]byte); ok {
		typ = "text/plain"
		body = []byte(base64.StdEncoding.EncodeToString(raw))
	} else if in != nil {
		body, err = json.Marshal(in)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, path, bytes.NewReader(body))
	if err != nil {
		return protocol.ErrInvalidTarget
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Prefer", `IdType="ImmutableId"`)
	if in != nil {
		req.Header.Set("Content-Type", typ)
	}
	client := http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if path == root+"me/sendMail" {
			return errors.New("Microsoft Graph 提交结果未知，请检查已发送邮件后再重试")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Microsoft Graph 连接失败，请检查网络")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 410:
		return errDeltaExpired
	case 401:
		return oauth.ErrReauthorize
	case 403:
		return errors.New("Microsoft Graph 拒绝访问，请检查邮件权限或组织策略")
	case 404:
		return protocol.Permanent(protocol.ErrInvalidTarget)
	case 413:
		return errors.New("邮件超过 Microsoft Graph 单次提交大小限制")
	case 429:
		return errors.New("Microsoft Graph 请求过于频繁，请稍后重试")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Microsoft Graph 请求失败（HTTP %d）", res.StatusCode)
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*[]byte); ok {
		*raw, err = io.ReadAll(io.LimitReader(res.Body, mail.MaxMessageSize+1))
		if len(*raw) > mail.MaxMessageSize {
			return errors.New("邮件超过大小限制")
		}
		return err
	}
	if json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out) != nil {
		return errors.New("Microsoft Graph 返回的数据无效")
	}
	return nil
}

func validID(id string) bool { return id != "" && !strings.ContainsAny(id, "./?#\\\r\n% ") }

func (b *backend) message(ctx context.Context, folder string, s mail.Summary) (string, error) {
	if !validID(folder) || s.Validity != generation || s.UID == 0 || b.client.IDs == nil {
		return "", protocol.Permanent(protocol.ErrInvalidTarget)
	}
	id, err := b.client.IDs.RemoteID(ctx, b.account, uint32(s.UID))
	if err != nil {
		return "", err
	}
	if !validID(id) || s.RemoteID != "" && s.RemoteID != id {
		return "", protocol.Permanent(protocol.ErrInvalidTarget)
	}
	return "me/messages/" + id, nil
}

func (b *backend) Raw(ctx context.Context, folder string, s mail.Summary) ([]byte, error) {
	p, err := b.message(ctx, folder, s)
	if err != nil {
		return nil, err
	}
	var raw []byte
	err = b.call(ctx, "GET", p+"/$value", nil, &raw)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (b *backend) Seen(ctx context.Context, folder string, s mail.Summary, seen bool) error {
	p, err := b.message(ctx, folder, s)
	if err != nil {
		return err
	}
	return b.call(ctx, "PATCH", p, map[string]bool{"isRead": seen}, nil)
}

func (b *backend) Move(ctx context.Context, folder string, s mail.Summary, to string) error {
	if !validID(to) || folder == to {
		return protocol.Permanent(protocol.ErrInvalidTarget)
	}
	p, err := b.message(ctx, folder, s)
	if err != nil {
		return err
	}
	return b.call(ctx, "POST", p+"/move", map[string]string{"destinationId": to}, nil)
}

func (b *backend) Submit(ctx context.Context, i account.Identity, d mail.Draft) (protocol.Delivery, error) {
	if i.ID != b.account.ID || i.Grant != b.account.Grant || !strings.EqualFold(i.Email, b.account.Email) {
		return protocol.Delivery{}, protocol.ErrInvalidTarget
	}
	raw, _, err := codec.BuildMessage(i, d)
	if err != nil {
		return protocol.Delivery{}, err
	}
	if d.Bcc != "" {
		raw = append([]byte("Bcc: "+d.Bcc+"\r\n"), raw...)
	}
	err = b.call(ctx, "POST", "me/sendMail", raw, nil)
	return protocol.Delivery{Accepted: err == nil}, err
}

// Graph's create-message endpoint creates drafts, not imported sent copies.
func (*backend) Archive(context.Context, account.Identity, []byte, bool) error {
	return errors.New("Microsoft Graph 不支持导入独立 SMTP 已发送副本")
}

func (b *backend) ReadMessages(ctx context.Context, folder string, items []mail.Summary, deliver func(mail.Summary, mail.Message, error)) error {
	return protocol.ReadMessages(ctx, b, folder, items, deliver)
}

func (b *backend) PrefetchWithYield(ctx context.Context, folder string, items []mail.Summary, save func(mail.Summary, []byte) error, yield func() bool) error {
	return protocol.PrefetchWithYield(ctx, b, folder, items, save, yield)
}
