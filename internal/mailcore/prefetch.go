package mailcore

import (
	"context"
	"errors"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// Prefetch uses EXAMINE + BODY.PEEK on the existing read-only session.
// An unseen message must stay unseen until the user actually opens it.
func (s *Session) Prefetch(ctx context.Context, folder string, items []mail.Summary, save func(mail.Summary, []byte) error) error {
	return s.PrefetchWithYield(ctx, folder, items, save, nil)
}

// PrefetchWithYield fetches items until completion, cancellation, or yield
// reports that higher-priority work is ready. Yielding leaves the session
// open so the caller can resume the remaining items later.
func (s *Session) PrefetchWithYield(ctx context.Context, folder string, items []mail.Summary, save func(mail.Summary, []byte) error, yield func() bool) error {
	if len(items) == 0 {
		return nil
	}
	// Transport lifetime is tied to the session/worker, not to a cancellable
	// prefetch batch. A higher-priority sync can stop this batch between
	// messages without tearing down the shared IMAP connection.
	runCtx := s.lifetime
	if runCtx == nil {
		runCtx = context.Background()
	}
	return s.run(runCtx, func() error {
		source, _ := items[0].Source(folder)
		sel, err := s.examineLocked(source)
		if err != nil {
			return err
		}
		for _, item := range items {
			if yield != nil && yield() {
				return ErrPrefetchYield
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			name, ref := item.Source(folder)
			if name != source || ref.UID == 0 || ref.Validity == 0 || ref.Validity != sel.UIDValidity {
				return errors.New("mailbox changed during prefetch")
			}
			raw, err := fetchRaw(s.client, ref, 5<<20)
			if err != nil {
				return err
			}
			if err = save(item, raw); err != nil {
				return err
			}
		}
		return nil
	})
}

func (c Client) Prefetch(ctx context.Context, a account.Account, folder string, items []mail.Summary, save func(mail.Summary, []byte) error) error {
	if len(items) == 0 {
		return nil
	}
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return err
	}
	defer session.Close()
	return session.PrefetchWithYield(ctx, folder, items, save, nil)
}

// Idle waits for server events, a wake signal, cancellation, or max. The
// selected mailbox must already have been opened with EXAMINE. It returns
// (true, nil) when the server reported an unsolicited mailbox/flag event.
func (s *Session) Idle(ctx context.Context, wake <-chan struct{}, max time.Duration) (bool, error) {
	if !s.client.Caps().Has(imap.CapIdle) {
		return false, ErrIdleUnsupported
	}
	if max <= 0 {
		max = time.Minute
	}
	cmd, err := s.client.Idle()
	if err != nil {
		return false, err
	}
	stop := context.AfterFunc(ctx, func() { s.client.Close() })
	defer stop()
	timer := time.NewTimer(max)
	defer timer.Stop()
	stopIdle := func() error {
		closeErr := cmd.Close()
		waitErr := cmd.Wait()
		if closeErr != nil {
			return closeErr
		}
		return waitErr
	}
	select {
	case <-ctx.Done():
		_ = stopIdle()
		return false, ctx.Err()
	case <-s.client.Closed():
		_ = stopIdle()
		return false, errors.New("IMAP connection closed during IDLE")
	case <-wake:
		return false, stopIdle()
	case <-s.events:
		return true, stopIdle()
	case <-timer.C:
		return false, stopIdle()
	}
}
