package mailcore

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
	"slices"
	"strings"
	"time"

	"github.com/weilence/mailvell/internal/mailauth"
)

type gmailBackend struct {
	client  Client
	account Account
}

const gmailBase = "https://gmail.googleapis.com/gmail/v1/users/me/"
const gmailAll = "ALL"
const gmailGeneration = 1 // Opaque IDs never change within a Gmail account.

var errGmailMissing = errors.New("Gmail 资源不存在")
var errGmailResponse = errors.New("Gmail 返回了无效数据")

type gmailProfile struct{ EmailAddress, HistoryID string }

func verifyGmail(ctx context.Context, email, token string) error {
	var profile gmailProfile
	if err := gmailRequest(ctx, token, "profile", nil, nil, &profile); err != nil {
		return err
	}
	if !strings.EqualFold(profile.EmailAddress, email) {
		return errors.New("Google 登录账号与填写的邮箱不一致")
	}
	return nil
}

func (g *gmailBackend) request(ctx context.Context, path string, q url.Values, in, out any) error {
	if g.account.Grant.Provider != mailauth.Google || g.account.Protocol() != Gmail {
		return errors.New("Gmail API 需要对应的 Google 授权")
	}
	token, err := g.client.OAuth.Access(ctx, g.account.Grant)
	if err != nil {
		return err
	}
	return gmailRequest(ctx, token, path, q, in, out)
}

// URLs, server error bodies and headers can contain private mailbox data.
// Never surface them in errors or forward credentials across redirects.
func gmailRequest(ctx context.Context, token, path string, q url.Values, in, out any) error {
	method := http.MethodGet
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		method = http.MethodPost
	}
	endpoint := gmailBase + path
	if len(q) > 0 {
		endpoint += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return ErrInvalidTarget
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Gmail API 连接失败，请检查网络")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401:
		return mailauth.ErrReauthorize
	case http.StatusForbidden, http.StatusTooManyRequests:
		return gmailAccessError(resp.StatusCode, resp.Body)
	case 404:
		return errGmailMissing
	case 400:
		return permanent(errors.New("Gmail 不接受该请求"))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Gmail API 请求失败（HTTP %d）", resp.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2*MaxMessageSize)).Decode(out) != nil {
		return errGmailResponse
	}
	return nil
}

// Google returns both legacy errors[].reason and structured ErrorInfo.
// Only translate known codes. Messages, metadata and links may identify
// the account or Cloud project and must not reach the UI or offline queue.
func gmailAccessError(status int, body io.Reader) error {
	type reason struct{ Reason string }
	var response struct {
		Error struct{ Details, Errors []reason }
	}
	if json.NewDecoder(io.LimitReader(body, 64<<10)).Decode(&response) == nil {
		for _, entry := range append(response.Error.Details, response.Error.Errors...) {
			switch entry.Reason {
			case "SERVICE_DISABLED", "accessNotConfigured":
				return errors.New("当前 OAuth 客户端所属的 Google Cloud 项目未启用 Gmail API，请启用后等待几分钟再试（SERVICE_DISABLED）")
			case "ACCESS_TOKEN_SCOPE_INSUFFICIENT", "insufficientPermissions":
				return errors.New("缺少 Gmail 读写权限，请重新授权并允许 Mailvell 访问邮件（gmail.modify）")
			case "domainPolicy", "ORG_RESTRICTION_VIOLATION":
				return errors.New("组织策略限制了 Gmail 访问，请联系 Google Workspace 管理员确认是否允许 Mailvell")
			case "dailyLimitExceeded", "quotaExceeded", "QUOTA_EXCEEDED":
				return errors.New("Gmail API 配额已用尽，请检查 Google Cloud 项目的配额或等待配额重置")
			case "rateLimitExceeded", "userRateLimitExceeded", "RATE_LIMIT_EXCEEDED":
				return errors.New("Gmail API 请求过于频繁，请稍后重试")
			}
		}
	}
	if status == http.StatusTooManyRequests {
		return errors.New("Gmail API 暂时限制请求，请稍后重试（HTTP 429）")
	}
	return errors.New("Gmail API 拒绝访问（HTTP 403），请确认 OAuth 客户端所属项目已启用 Gmail API，并检查账号访问策略")
}

func (g *gmailBackend) Open(ctx context.Context) (MailboxSession, error) {
	if g.client.IDs == nil {
		return nil, errors.New("邮件索引不可用")
	}
	return g, ctx.Err()
}
func (g *gmailBackend) Close() error { return nil }

func (g *gmailBackend) Folders(ctx context.Context) ([]Folder, error) {
	var data struct {
		Labels []struct{ ID, Name, Type string }
	}
	if err := g.request(ctx, "labels", nil, nil, &data); err != nil {
		return nil, err
	}
	var custom []Folder
	present := map[string]bool{gmailAll: true}
	for _, l := range data.Labels {
		if l.ID == "" {
			continue
		}
		if l.Type == "user" {
			custom = append(custom, Folder{Name: l.ID, Display: l.Name, Label: true, Selectable: true})
			continue
		}
		present[l.ID] = true
	}
	roles := map[string]FolderRole{"INBOX": RoleInbox, "STARRED": RoleStarred, "IMPORTANT": RoleImportant, "SENT": RoleSent, "DRAFT": RoleDrafts, "SPAM": RoleJunk, "TRASH": RoleTrash, gmailAll: RoleAll}
	var folders []Folder
	for id, role := range roles {
		if present[id] {
			folders = append(folders, Folder{Name: id, Selectable: true,
				Label:  id == "IMPORTANT" || id == "STARRED" || id == "INBOX",
				NoMove: id == "SENT" || id == "DRAFT" || id == "STARRED" || id == "IMPORTANT",
				Role:   role,
			})
		}
	}
	folders = append(folders, gmailLabelHierarchy(custom)...)
	orderFolders(folders)
	return folders, nil
}

func (g *gmailBackend) id(ctx context.Context, s Summary) (string, error) {
	if s.Validity != gmailGeneration || s.UID == 0 || g.client.IDs == nil {
		return "", permanent(ErrInvalidTarget)
	}
	id, err := g.client.IDs.RemoteID(ctx, g.account, uint32(s.UID))
	if err != nil {
		return "", err
	}
	if !validGmailID(id) || s.RemoteID != "" && id != s.RemoteID {
		return "", permanent(ErrInvalidTarget)
	}
	return id, nil
}
func validGmailID(id string) bool { return id != "" && !strings.ContainsAny(id, "./?#\\\r\n% ") }

func (g *gmailBackend) Raw(ctx context.Context, _ string, s Summary) ([]byte, error) {
	if s.Size > MaxMessageSize {
		return nil, errors.New("邮件超过 25 MiB 预览限制")
	}
	id, err := g.id(ctx, s)
	if err != nil {
		return nil, err
	}
	var msg struct{ ID, Raw string }
	if err = g.request(ctx, "messages/"+url.PathEscape(id), url.Values{"format": {"raw"}, "fields": {"id,raw"}}, nil, &msg); err != nil {
		return nil, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(msg.Raw, "="))
	if err != nil || msg.ID != id || len(raw) == 0 || len(raw) > MaxMessageSize {
		return nil, errGmailResponse
	}
	return raw, nil
}

func (g *gmailBackend) ReadMessages(ctx context.Context, folder string, items []Summary, deliver func(Summary, Message, error)) error {
	for _, s := range items {
		raw, err := g.Raw(ctx, folder, s)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			deliver(s, Message{}, err)
			continue
		}
		m, err := DecodeMessage(s, raw)
		m.Raw = raw
		deliver(s, m, err)
	}
	return nil
}
func (g *gmailBackend) PrefetchWithYield(ctx context.Context, folder string, items []Summary, save func(Summary, []byte) error, yield func() bool) error {
	for _, s := range items {
		if yield != nil && yield() {
			return ErrPrefetchYield
		}
		raw, err := g.Raw(ctx, folder, s)
		if err != nil {
			return err
		}
		if err = save(s, raw); err != nil {
			return err
		}
	}
	return nil
}

func (g *gmailBackend) modify(ctx context.Context, s Summary, add, remove []string) error {
	id, err := g.id(ctx, s)
	if err != nil {
		return err
	}
	payload := map[string][]string{}
	if len(add) > 0 {
		payload["addLabelIds"] = add
	}
	if len(remove) > 0 {
		payload["removeLabelIds"] = remove
	}
	err = g.request(ctx, "messages/"+url.PathEscape(id)+"/modify", nil, payload, nil)
	if errors.Is(err, errGmailMissing) {
		return nil
	}
	return err
}
func (g *gmailBackend) SetLabel(ctx context.Context, s Summary, id string, enabled bool) error {
	if !validGmailID(id) || slices.Contains([]string{"TRASH", "SPAM", "DRAFT", "SENT", gmailAll}, id) {
		return permanent(ErrInvalidTarget)
	}
	if enabled {
		return g.modify(ctx, s, []string{id}, nil)
	}
	return g.modify(ctx, s, nil, []string{id})
}
func (g *gmailBackend) Seen(ctx context.Context, _ string, s Summary, seen bool) error {
	if seen {
		return g.modify(ctx, s, nil, []string{"UNREAD"})
	}
	return g.modify(ctx, s, []string{"UNREAD"}, nil)
}

// gmailMoveLabels is shared by offline projection and remote mutation.
// Trash and untrash use dedicated endpoints on the server.
func gmailMoveLabels(from, to string) (add, remove []string) {
	if to == "TRASH" {
		return []string{"TRASH"}, nil
	}
	if to == gmailAll {
		remove = []string{"INBOX"}
	} else {
		add = []string{to}
	}
	if from == "SPAM" || to != gmailAll && !slices.Contains([]string{gmailAll, "SENT", "DRAFT", "TRASH"}, from) {
		remove = append(remove, from)
	}
	return
}

// ApplyGmailMove updates the local view and reports whether the message
// still belongs in the source list (for example, All Mail).
func (s *Summary) ApplyGmailMove(from, to string) bool {
	add, remove := gmailMoveLabels(from, to)
	if from == "TRASH" {
		s.SetLabel("TRASH", false)
	}
	for _, id := range remove {
		s.SetLabel(id, false)
	}
	for _, id := range add {
		s.SetLabel(id, true)
	}
	return slices.Contains(s.GmailFolders(), from)
}

func (g *gmailBackend) Move(ctx context.Context, from string, s Summary, to string) error {
	if from == "" || to == "" || from == to || to == "SENT" || to == "DRAFT" {
		return permanent(ErrInvalidTarget)
	}
	if to == "TRASH" {
		id, err := g.id(ctx, s)
		if err != nil {
			return err
		}
		err = g.request(ctx, "messages/"+url.PathEscape(id)+"/trash", nil, struct{}{}, nil)
		if errors.Is(err, errGmailMissing) {
			return nil
		}
		return err
	}
	add, remove := gmailMoveLabels(from, to)
	if from == "TRASH" {
		id, err := g.id(ctx, s)
		if err != nil {
			return err
		}
		if err = g.request(ctx, "messages/"+url.PathEscape(id)+"/untrash", nil, struct{}{}, nil); err != nil {
			return err
		}
	}
	return g.modify(ctx, s, add, remove)
}

func (g *gmailBackend) Submit(ctx context.Context, i Identity, d Draft) (Delivery, error) {
	if i.ID != g.account.ID || i.Grant != g.account.Grant || !strings.EqualFold(i.Email, g.account.Email) {
		return Delivery{}, ErrInvalidTarget
	}
	raw, _, err := BuildMessage(i, d)
	if err != nil {
		return Delivery{}, err
	}
	if d.Bcc != "" {
		raw = append([]byte("Bcc: "+d.Bcc+"\r\n"), raw...)
	}
	payload := map[string]string{"raw": base64.RawURLEncoding.EncodeToString(raw)}
	if d.RemoteThread != "" && d.InReplyTo != "" {
		payload["threadId"] = d.RemoteThread
	}
	if err = g.request(ctx, "messages/send", nil, payload, nil); err != nil {
		return Delivery{}, err
	}
	return Delivery{Accepted: true}, nil
}

func (g *gmailBackend) Archive(ctx context.Context, i Identity, raw []byte, retry bool) error {
	if i.AccountID != g.account.ID || i.ID == g.account.ID || len(raw) == 0 {
		return ErrInvalidTarget
	}
	if retry {
		id := parseHeaders(raw).MessageID
		if id == "" {
			return ErrInvalidTarget
		}
		var found struct{ Messages []struct{ ID string } }
		if err := g.request(ctx, "messages", url.Values{"q": {"rfc822msgid:" + id}, "includeSpamTrash": {"true"}}, nil, &found); err != nil {
			return err
		}
		if len(found.Messages) > 0 {
			return nil
		}
	}
	// Gmail assigns SENT itself. It cannot be set manually on an
	// independently submitted MIME copy. Without a user label the copy is
	// still available in All Mail.
	payload := map[string]any{"raw": base64.RawURLEncoding.EncodeToString(raw)}
	if name := strings.TrimSpace(i.SentFolder); name != "" && name != "SENT" {
		folders, err := g.Folders(ctx)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(folders, func(f Folder) bool {
			return f.Label && f.Name != "INBOX" && !f.NoMove && (f.Name == name || f.Display == name)
		})
		if index < 0 {
			return ErrFolderMissing
		}
		payload["labelIds"] = []string{folders[index].Name}
	}
	return g.request(ctx, "messages", nil, payload, nil)
}
