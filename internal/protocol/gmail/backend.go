package gmail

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
	"sync"
	"time"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/mailauth"

	acct "github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/protocol"
)

func New(c protocol.Connection, a acct.Account) protocol.Backend {
	return &gmailBackend{client: c, account: a}
}

type gmailBackend struct {
	client  protocol.Connection
	account acct.Account
}

const gmailBase = "https://gmail.googleapis.com/gmail/v1/users/me/"

const gmailGeneration = 1 // Opaque IDs never change within a Gmail account.

var errGmailMissing = errors.New("Gmail 资源不存在")
var errGmailResponse = errors.New("Gmail 返回了无效数据")

type gmailProfile struct{ EmailAddress, HistoryID string }

func Verify(ctx context.Context, email, token string) error {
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
	if g.account.Grant.Provider != mailauth.Google || g.account.Protocol() != acct.Gmail {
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
		return protocol.ErrInvalidTarget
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
		return protocol.Permanent(errors.New("Gmail 不接受该请求"))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Gmail API 请求失败（HTTP %d）", resp.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2*mail.MaxMessageSize)).Decode(out) != nil {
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

func (g *gmailBackend) Open(ctx context.Context) (protocol.MailboxSession, error) {
	if g.client.IDs == nil {
		return nil, errors.New("邮件索引不可用")
	}
	return g, ctx.Err()
}
func (g *gmailBackend) Close() error { return nil }

func (g *gmailBackend) Folders(ctx context.Context) ([]mail.Folder, error) {
	var data struct {
		Labels []struct{ ID, Name, Type string }
	}
	if err := g.request(ctx, "labels", nil, nil, &data); err != nil {
		return nil, err
	}
	var custom []mail.Folder
	present := map[string]bool{mail.GmailAll: true}
	for _, l := range data.Labels {
		if l.ID == "" {
			continue
		}
		if l.Type == "user" {
			custom = append(custom, mail.Folder{Name: l.ID, Display: l.Name, Label: true, Selectable: true})
			continue
		}
		present[l.ID] = true
	}
	roles := map[string]mail.FolderRole{"INBOX": mail.RoleInbox, "STARRED": mail.RoleStarred, "IMPORTANT": mail.RoleImportant, "SENT": mail.RoleSent, "DRAFT": mail.RoleDrafts, "SPAM": mail.RoleJunk, "TRASH": mail.RoleTrash, mail.GmailAll: mail.RoleAll}
	var folders []mail.Folder
	for id, role := range roles {
		if present[id] {
			folders = append(folders, mail.Folder{Name: id, Selectable: true,
				Label:  id == "IMPORTANT" || id == "STARRED" || id == "INBOX",
				NoMove: id == "SENT" || id == "DRAFT" || id == "STARRED" || id == "IMPORTANT",
				Role:   role,
			})
		}
	}
	folders = append(folders, gmailLabelHierarchy(custom)...)
	protocol.OrderFolders(folders)
	return folders, nil
}

func (g *gmailBackend) id(ctx context.Context, s mail.Summary) (string, error) {
	if s.Validity != gmailGeneration || s.UID == 0 || g.client.IDs == nil {
		return "", protocol.Permanent(protocol.ErrInvalidTarget)
	}
	id, err := g.client.IDs.RemoteID(ctx, g.account, uint32(s.UID))
	if err != nil {
		return "", err
	}
	if !validGmailID(id) || s.RemoteID != "" && id != s.RemoteID {
		return "", protocol.Permanent(protocol.ErrInvalidTarget)
	}
	return id, nil
}
func validGmailID(id string) bool { return id != "" && !strings.ContainsAny(id, "./?#\\\r\n% ") }

func (g *gmailBackend) Raw(ctx context.Context, _ string, s mail.Summary) ([]byte, error) {
	if s.Size > mail.MaxMessageSize {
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
	if err != nil || msg.ID != id || len(raw) == 0 || len(raw) > mail.MaxMessageSize {
		return nil, errGmailResponse
	}
	return raw, nil
}

func (g *gmailBackend) ReadMessages(ctx context.Context, folder string, items []mail.Summary, deliver func(mail.Summary, mail.Message, error)) error {
	for _, s := range items {
		raw, err := g.Raw(ctx, folder, s)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			deliver(s, mail.Message{}, err)
			continue
		}
		m, err := codec.DecodeMessage(s, raw)
		m.Raw = raw
		deliver(s, m, err)
	}
	return nil
}
func (g *gmailBackend) PrefetchWithYield(ctx context.Context, folder string, items []mail.Summary, save func(mail.Summary, []byte) error, yield func() bool) error {
	for _, s := range items {
		if yield != nil && yield() {
			return protocol.ErrPrefetchYield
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

func (g *gmailBackend) modify(ctx context.Context, s mail.Summary, add, remove []string) error {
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
func (g *gmailBackend) SetLabel(ctx context.Context, s mail.Summary, id string, enabled bool) error {
	if !validGmailID(id) || slices.Contains([]string{"TRASH", "SPAM", "DRAFT", "SENT", mail.GmailAll}, id) {
		return protocol.Permanent(protocol.ErrInvalidTarget)
	}
	if enabled {
		return g.modify(ctx, s, []string{id}, nil)
	}
	return g.modify(ctx, s, nil, []string{id})
}
func (g *gmailBackend) Seen(ctx context.Context, _ string, s mail.Summary, seen bool) error {
	if seen {
		return g.modify(ctx, s, nil, []string{"UNREAD"})
	}
	return g.modify(ctx, s, []string{"UNREAD"}, nil)
}

func (g *gmailBackend) Move(ctx context.Context, from string, s mail.Summary, to string) error {
	if from == "" || to == "" || from == to || to == "SENT" || to == "DRAFT" {
		return protocol.Permanent(protocol.ErrInvalidTarget)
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
	add, remove := mail.GmailMoveLabels(from, to)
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

func (g *gmailBackend) Submit(ctx context.Context, i acct.Identity, d mail.Draft) (protocol.Delivery, error) {
	if i.ID != g.account.ID || i.Grant != g.account.Grant || !strings.EqualFold(i.Email, g.account.Email) {
		return protocol.Delivery{}, protocol.ErrInvalidTarget
	}
	raw, _, err := codec.BuildMessage(i, d)
	if err != nil {
		return protocol.Delivery{}, err
	}
	if d.Bcc != "" {
		raw = append([]byte("Bcc: "+d.Bcc+"\r\n"), raw...)
	}
	payload := map[string]string{"raw": base64.RawURLEncoding.EncodeToString(raw)}
	if d.RemoteThread != "" && d.InReplyTo != "" {
		payload["threadId"] = d.RemoteThread
	}
	if err = g.request(ctx, "messages/send", nil, payload, nil); err != nil {
		return protocol.Delivery{}, err
	}
	return protocol.Delivery{Accepted: true}, nil
}

func (g *gmailBackend) Archive(ctx context.Context, i acct.Identity, raw []byte, retry bool) error {
	if i.AccountID != g.account.ID || i.ID == g.account.ID || len(raw) == 0 {
		return protocol.ErrInvalidTarget
	}
	if retry {
		id := codec.ParseHeaders(raw).MessageID
		if id == "" {
			return protocol.ErrInvalidTarget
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
		index := slices.IndexFunc(folders, func(f mail.Folder) bool {
			return f.Label && f.Name != "INBOX" && !f.NoMove && (f.Name == name || f.Display == name)
		})
		if index < 0 {
			return protocol.ErrFolderMissing
		}
		payload["labelIds"] = []string{folders[index].Name}
	}
	return g.request(ctx, "messages", nil, payload, nil)
}

// Gmail's label names carry the path, but only opaque label IDs may be
// sent to the API. Resolve all real parents before creating missing ones.
func gmailLabelHierarchy(labels []mail.Folder) []mail.Folder {
	ids := map[string]string{}
	for _, f := range labels {
		ids[f.Display] = f.Name
	}
	for i := 0; i < len(labels); i++ {
		path := labels[i].Display
		j := strings.LastIndexByte(path, '/')
		if j <= 0 || j == len(path)-1 {
			continue
		}
		parent := path[:j]
		if ids[parent] == "" {
			ids[parent] = "\x00label:" + parent
			labels = append(labels, mail.Folder{Name: ids[parent], Display: parent})
		}
		labels[i].ParentID = ids[parent]
		labels[i].Display = path[j+1:]
	}
	return labels
}

func (g *gmailBackend) UnreadCounts(ctx context.Context, folders []string) map[string]uint32 {
	counts := make(map[string]uint32)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, f := range folders {
		wg.Go(func() {
			n, err := g.unreadCount(ctx, f)
			if err == nil {
				mu.Lock()
				counts[f] = n
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return counts
}

func (g *gmailBackend) unreadCount(ctx context.Context, folder string) (uint32, error) {
	if !validGmailID(folder) {
		return 0, protocol.ErrInvalidTarget
	}
	if folder != mail.GmailAll {
		var data struct{ MessagesUnread *uint32 }
		err := g.request(ctx, "labels/"+url.PathEscape(folder), url.Values{"fields": {"messagesUnread"}}, nil, &data)
		if err != nil {
			return 0, err
		}
		if data.MessagesUnread == nil {
			return 0, errGmailResponse
		}
		return *data.MessagesUnread, nil
	}
	// All Mail is synthetic. UNREAD can also include Spam and Trash, and
	// messages.list's resultSizeEstimate isn't an exact count. Only ask for
	// IDs, with the default exclusion of Spam and Trash.
	q := url.Values{"labelIds": {"UNREAD"}, "maxResults": {"500"}, "fields": {"nextPageToken,messages/id"}}
	var total uint32
	for {
		var page struct {
			Messages      []struct{ ID string }
			NextPageToken string
		}
		if err := g.request(ctx, "messages", q, nil, &page); err != nil {
			return 0, err
		}
		total += uint32(len(page.Messages))
		if page.NextPageToken == "" {
			return total, nil
		}
		if page.NextPageToken == q.Get("pageToken") {
			return 0, errGmailResponse
		}
		q.Set("pageToken", page.NextPageToken)
	}
}
