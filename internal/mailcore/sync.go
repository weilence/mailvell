package mailcore

import (
	"context"
	"slices"
	"sort"

	"github.com/emersion/go-imap/v2"
	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
)

// SyncState identifies the cached messages of one folder at a UIDVALIDITY.
type SyncState struct {
	NeedsPage        bool // Account history exists but this label has no pagination baseline.
	Validity         uint32
	UIDNext          mail.LocalID
	HighestModSeq    uint64
	Cursor, NextPage string
	UIDs             []mail.LocalID
	HeaderUIDs       []mail.LocalID
}

// SyncChanges describes what an incremental refresh found. Full asks the
// caller to reload the newest page instead: the folder's UIDVALIDITY changed
// or more than limit messages are new. Existing holds the seen flag for every
// cached UID still present; Removed lists cached UIDs that vanished.
type SyncChanges struct {
	Validity         uint32
	Full             bool
	More             bool
	Added            []mail.Summary
	Existing         map[mail.LocalID]bool
	Removed          []mail.LocalID
	UIDNext          mail.LocalID
	HighestModSeq    uint64
	Cursor, NextPage string
	FullPage         *FolderPage
	Headers          map[mail.LocalID]mail.HeaderUpdate
}

// Sync compares the cached UIDs with the mailbox without downloading
// envelopes for messages already cached. It fetches flags for the cached
// UIDs and envelopes only for UIDs newer than the highest cached one.
func (c Client) Sync(ctx context.Context, a account.Account, folder string, state SyncState, limit uint32) (SyncChanges, error) {
	session, err := c.Backend(a).Open(ctx)
	if err != nil {
		return SyncChanges{Validity: state.Validity}, err
	}
	defer session.Close()
	return session.Sync(ctx, folder, state, limit)
}

// Sync performs a read-only incremental refresh. When CONDSTORE is
// advertised and the mailbox has a nonzero HIGHESTMODSEQ, changed flags are
// fetched with CHANGEDSINCE and expunges are reconciled with a separate UID
// search: sparse CHANGEDSINCE results are never interpreted as deletion.
// Without CONDSTORE, or when the server reports NOMODSEQ (represented by the
// library as HighestModSeq == 0), it performs a full flag/UId reconciliation.
func (s *Session) Sync(ctx context.Context, folder string, state SyncState, limit uint32) (SyncChanges, error) {
	changes := SyncChanges{Validity: state.Validity}
	if limit == 0 || limit > 200 {
		limit = 100
	}
	if state.Validity == 0 {
		changes.Full = true
		return changes, nil
	}
	var known imap.UIDSet
	highest := imap.UID(0)
	for _, uid := range state.UIDs {
		if uid == 0 {
			changes.Full = true
			return changes, nil
		}
		known.AddNum(imap.UID(uid))
		if imap.UID(uid) > highest {
			highest = imap.UID(uid)
		}
	}
	err := s.run(ctx, func() error {
		cl := s.client
		sel, err := s.examineLocked(folder)
		if err != nil {
			return err
		}
		changes.Validity = sel.UIDValidity
		if sel.UIDValidity != state.Validity {
			changes.Full = true
			page, pageErr := s.listPageLocked(sel, 0, limit)
			if pageErr != nil {
				return pageErr
			}
			changes.FullPage = &page
			return nil
		}
		if len(state.HeaderUIDs) != 0 {
			changes.Headers = make(map[mail.LocalID]mail.HeaderUpdate, len(state.HeaderUIDs))
			for batch := range slices.Chunk(state.HeaderUIDs, 100) {
				var set imap.UIDSet
				for _, uid := range batch {
					set.AddNum(imap.UID(uid))
				}
				messages, err := cl.Fetch(set, &imap.FetchOptions{
					UID: true, BodySection: []*imap.FetchItemBodySection{headerSection()},
				}).Collect()
				if err != nil {
					return err
				}
				for _, message := range messages {
					if set.Contains(message.UID) {
						changes.Headers[mail.LocalID(message.UID)] = headersFromFetch(message)
					}
				}
			}
		}
		condStore := cl.Caps().Has(imap.CapCondStore) && sel.HighestModSeq > 0
		baseline := condStore && state.HighestModSeq > 0 && sel.HighestModSeq >= state.HighestModSeq

		// With a complete CONDSTORE baseline, an identical UIDNEXT and
		// HIGHESTMODSEQ proves that nothing in the mailbox changed.
		if baseline && state.UIDNext > 0 && mail.LocalID(sel.UIDNext) == state.UIDNext && sel.HighestModSeq == state.HighestModSeq {
			changes.UIDNext = mail.LocalID(sel.UIDNext)
			changes.HighestModSeq = sel.HighestModSeq
			changes.More = int(sel.NumMessages) > len(state.UIDs)
			return nil
		}

		present := make(map[mail.LocalID]bool, len(state.UIDs))
		if baseline {
			changes.Existing = make(map[mail.LocalID]bool)
			if len(state.UIDs) > 0 {
				fetched, fetchErr := cl.Fetch(known, &imap.FetchOptions{
					UID: true, Flags: true, ModSeq: true, ChangedSince: state.HighestModSeq,
				}).Collect()
				if fetchErr != nil {
					return fetchErr
				}
				for _, m := range fetched {
					changes.Existing[mail.LocalID(m.UID)] = flagsSeen(m.Flags)
				}
				// CHANGEDSINCE is sparse and does not report expunges.
				// UID SEARCH is the authoritative presence check without QRESYNC.
				found, searchErr := cl.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{known}}, &imap.SearchOptions{}).Wait()
				if searchErr != nil {
					return searchErr
				}
				for _, uid := range found.AllUIDs() {
					if known.Contains(uid) {
						present[mail.LocalID(uid)] = true
					}
				}
				for _, uid := range state.UIDs {
					if !present[uid] {
						changes.Removed = append(changes.Removed, uid)
					}
				}
			}
		} else {
			// Establish a baseline or degrade for servers without CONDSTORE /
			// with NOMODSEQ: fetch the flags of every known UID.
			changes.Existing = make(map[mail.LocalID]bool)
			if len(state.UIDs) > 0 {
				fetched, fetchErr := cl.Fetch(known, &imap.FetchOptions{UID: true, Flags: true}).Collect()
				if fetchErr != nil {
					return fetchErr
				}
				for _, m := range fetched {
					present[mail.LocalID(m.UID)] = true
					changes.Existing[mail.LocalID(m.UID)] = flagsSeen(m.Flags)
				}
				for _, uid := range state.UIDs {
					if !present[uid] {
						changes.Removed = append(changes.Removed, uid)
					}
				}
			}
		}
		if condStore {
			changes.HighestModSeq = sel.HighestModSeq
		} else {
			// Zero clears any stale baseline so the next pass also takes
			// the safe full-flag reconciliation path.
			changes.HighestModSeq = 0
		}
		changes.UIDNext = mail.LocalID(sel.UIDNext)

		// UIDs are allocated monotonically. UIDNEXT from the selection proves
		// the absence of newer mail and avoids an unnecessary search.
		searchNew := highest < ^imap.UID(0) &&
			(sel.UIDNext == 0 || uint64(sel.UIDNext) > uint64(highest)+1)
		if searchNew {
			var newer imap.UIDSet
			newer.AddRange(highest+1, 0)
			found, searchErr := cl.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{newer}}, &imap.SearchOptions{}).Wait()
			if searchErr != nil {
				return searchErr
			}
			var uids []imap.UID
			for _, uid := range found.AllUIDs() {
				// Some servers return the last message even when the range
				// starts above it; it is already part of the cached state.
				if uid > highest {
					uids = append(uids, uid)
				}
			}
			if len(uids) > int(limit) {
				changes.Full = true
				changes.Added = nil
				changes.Existing = nil
				changes.Removed = nil
				changes.More = false
				changes.UIDNext = 0
				changes.HighestModSeq = 0
				page, pageErr := s.listPageLocked(sel, 0, limit)
				if pageErr != nil {
					return pageErr
				}
				changes.FullPage = &page
				return nil
			}
			if len(uids) > 0 {
				var set imap.UIDSet
				set.AddNum(uids...)
				data, fetchErr := cl.Fetch(set, summaryFetchOptions()).Collect()
				if fetchErr != nil {
					return fetchErr
				}
				for _, m := range data {
					if m.UID > highest {
						changes.Added = append(changes.Added, summaryFromFetch(m, state.Validity))
					}
				}
				sort.SliceStable(changes.Added, func(i, j int) bool { return changes.Added[i].UID > changes.Added[j].UID })
			}
		}
		changes.More = int(sel.NumMessages) > len(present)+len(changes.Added)
		return nil
	})
	return changes, err
}

func flagsSeen(flags []imap.Flag) bool {
	for _, f := range flags {
		if f == imap.FlagSeen {
			return true
		}
	}
	return false
}
