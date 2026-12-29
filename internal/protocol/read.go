package protocol

import (
	"context"

	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mail/codec"
)

type RawReader interface {
	Raw(context.Context, string, mail.Summary) ([]byte, error)
}

func ReadMessages(ctx context.Context, reader RawReader, folder string, items []mail.Summary, deliver func(mail.Summary, mail.Message, error)) error {
	for _, s := range items {
		raw, err := reader.Raw(ctx, folder, s)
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
func PrefetchWithYield(ctx context.Context, reader RawReader, folder string, items []mail.Summary, save func(mail.Summary, []byte) error, yield func() bool) error {
	for _, s := range items {
		if yield != nil && yield() {
			return ErrPrefetchYield
		}
		raw, err := reader.Raw(ctx, folder, s)
		if err != nil {
			return err
		}
		if err = save(s, raw); err != nil {
			return err
		}
	}
	return nil
}
