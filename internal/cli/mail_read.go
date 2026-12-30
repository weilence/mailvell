package cli

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail/codec"
	"github.com/weilence/mailvell/internal/storage"
)

func newMailReadCmd(access *queryAccess) *cobra.Command {
	var offset, maxChars int
	cmd := &cobra.Command{
		Use:   "read <ID>",
		Short: "分段读取已缓存的纯文本正文",
		Args:  privateArgs(cobra.ExactArgs(1)),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]
			if !strings.HasPrefix(id, "m_") || offset < 0 || maxChars < 1 || maxChars > 100000 {
				return errUsage
			}
			pos, err := parseID(id)
			if err != nil {
				return err
			}
			ctx := c.Context()
			return access.withCache(c, func(db *storage.Cache, accounts []account.Account, result *page) error {
				boxes, ids, err := mailboxes(ctx, db, accounts, "")
				if err != nil {
					return err
				}
				hits, err := db.Query(ctx, boxes, storage.LocalQuery{Target: &pos, Limit: 1})
				if err != nil {
					return err
				}
				if len(hits) != 1 || messageID(hits[0]) != id {
					return errMissing
				}
				h := hits[0]
				r := summaryRecord(h, ids[h.Scope])
				if err := readBody(ctx, db, h, &r, offset, maxChars); err != nil {
					return err
				}
				result.Items = append(result.Items, r)
				return nil
			})
		},
	}
	flags := cmd.Flags()
	flags.IntVar(&offset, "offset", 0, "起始字符位置，从 0 开始")
	flags.IntVar(&maxChars, "max-chars", 10000, "每段字符数，范围 1 到 100000")
	flags.Bool("offline", true, "仅本地读取，当前版本始终离线")
	return cmd
}

func readBody(ctx context.Context, db *storage.Cache, h storage.Hit, r *record, offset, maxChars int) error {
	raw, err := db.Peek(ctx, h)
	if errors.Is(err, os.ErrNotExist) {
		return errUncached
	}
	if err != nil {
		return err
	}
	msg, err := codec.DecodeMessage(h.Summary, raw)
	if err != nil {
		return err
	}
	body := []rune(msg.Body)
	if offset > len(body) {
		return errUsage
	}
	end := min(len(body), offset+maxChars)
	part := string(body[offset:end])
	truncated := end < len(body)
	r.Body = &part
	r.Truncated = &truncated
	if truncated {
		r.NextOffset = &end
	}
	return nil
}
