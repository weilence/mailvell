package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/storage"
)

type mailFilters struct {
	query                         storage.LocalQuery
	folder, cursor, after, before string
	limit                         int
}

func (o *mailFilters) bind(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&o.query.From, "from", "", "发件人包含指定文字")
	f.StringVar(&o.query.To, "to", "", "收件人包含指定文字")
	f.StringVar(&o.query.Subject, "subject", "", "主题包含指定文字")
	f.IntVar(&o.limit, "limit", 20, "每页邮件数，范围 1 到 100")
	f.StringVar(&o.cursor, "cursor", "", "上一页返回的游标")
	f.StringVar(&o.folder, "folder", "", "限定文件夹角色或目录 ID")
	f.StringVar(&o.after, "after", "", "从该日开始（本地时间 YYYY-MM-DD）")
	f.StringVar(&o.before, "before", "", "截至该日之前（本地时间 YYYY-MM-DD）")
	f.BoolVar(&o.query.Unread, "unread", false, "仅未读")
	f.BoolVar(&o.query.HasAttachment, "has-attachment", false, "仅已知含附件")
}

func (o mailFilters) run(cmd *cobra.Command, access *queryAccess) error {
	if o.limit < 1 || o.limit > 100 {
		return errUsage
	}
	q := o.query
	q.Limit = o.limit + 1
	var err error
	if q.After, err = localDate(o.after); err != nil {
		return err
	}
	if q.Before, err = localDate(o.before); err != nil {
		return err
	}
	if q.Before != nil && q.After != nil && *q.Before <= *q.After {
		return errUsage
	}
	return access.withCache(cmd, func(db *storage.Cache, accounts []account.Account, result *page) error {
		return o.load(cmd.Context(), db, accounts, q, result)
	})
}

func localDate(value string) (*int64, error) {
	if value == "" {
		return nil, nil
	}
	day, err := time.ParseInLocation(time.DateOnly, value, time.Local)
	if err != nil {
		return nil, errUsage
	}
	ts := day.Unix()
	return &ts, nil
}

type cursor struct {
	Query    string
	Position storage.Position
}

func (o mailFilters) load(ctx context.Context, db *storage.Cache, accounts []account.Account, q storage.LocalQuery, result *page) error {
	boxes, ids, err := mailboxes(ctx, db, accounts, o.folder)
	if err != nil {
		return err
	}
	binding := digest(ids, o.folder, q)
	if o.cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(o.cursor)
		var c cursor
		if err != nil || json.Unmarshal(raw, &c) != nil || c.Query != binding {
			return errCursor
		}
		q.Cursor = &c.Position
	}
	hits, err := db.Query(ctx, boxes, q)
	if err != nil {
		return err
	}
	if len(hits) > o.limit {
		hits = hits[:o.limit]
		raw, _ := json.Marshal(cursor{binding, hits[o.limit-1].Position})
		next := base64.RawURLEncoding.EncodeToString(raw)
		result.Next = &next
	}
	for _, h := range hits {
		result.Items = append(result.Items, summaryRecord(h, ids[h.Scope]))
	}
	return nil
}
