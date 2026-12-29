package imap_test

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail"
	"github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/protocol"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
)

func mockIMAP(t *testing.T, opts imapmock.Options) (*imapmock.Server, mailcore.Client, account.Account) {
	t.Helper()
	srv, roots := imapmock.Scripted(t, opts)
	host, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	ac := account.Account{
		ID: "mock", Email: "user@example.org",
		Incoming: account.Endpoint{Host: host, Port: port, Username: "user", Security: "TLS"},
	}
	client := mailcore.Client{Secrets: testutil.Secrets{account.AccountSecret(ac.ID): "secret"}, Roots: roots}
	return srv, client, ac
}

func syncStateFromPage(page protocol.FolderPage) protocol.SyncState {
	state := protocol.SyncState{
		Validity: page.Validity, UIDNext: page.UIDNext,
		HighestModSeq: page.HighestModSeq,
	}
	for _, msg := range page.Items {
		state.UIDs = append(state.UIDs, msg.UID)
	}
	return state
}

func formatUIDs(items []mail.Summary) []mail.LocalID {
	out := make([]mail.LocalID, 0, len(items))
	for _, item := range items {
		out = append(out, item.UID)
	}
	return out
}

func TestCondStoreIncrementalSync(t *testing.T) {
	srv, client, ac := mockIMAP(t, imapmock.Options{Caps: []string{
		"IMAP4rev1", "CONDSTORE", "QRESYNC", "IDLE",
	}})
	srv.CreateFolder("INBOX")
	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	for j := 0; j < 3; j++ {
		srv.Append("INBOX", imapmock.Message{
			Subject: "Message " + string(rune('A'+j)), From: "sender@example.org",
			To: "user@example.org", Date: base.Add(time.Duration(j) * time.Hour),
			Raw: []byte("Subject: synthetic\r\n\r\nBody"),
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	page, err := client.ListPage(ctx, ac, "INBOX", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if page.Validity == 0 || page.UIDNext != 4 || page.HighestModSeq == 0 || len(page.Items) != 3 {
		t.Fatalf("initial page metadata: %+v", page)
	}
	state := syncStateFromPage(page)

	// Identical UIDNEXT and HIGHESTMODSEQ prove there is nothing to sync.
	srv.ResetCommands()
	same, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if same.Full || same.More || len(same.Added) != 0 || len(same.Existing) != 0 || len(same.Removed) != 0 {
		t.Fatalf("unchanged mailbox reported changes: %+v", same)
	}
	if srv.CommandCount("UID FETCH") != 0 || srv.CommandCount("UID SEARCH") != 0 {
		t.Fatalf("unchanged fast path issued data commands: %v", srv.Commands())
	}
	if srv.CommandCount("EXAMINE INBOX (CONDSTORE)") != 1 {
		t.Fatalf("select was not read-only CONDSTORE: %v", srv.Commands())
	}
	state.UIDNext, state.HighestModSeq = same.UIDNext, same.HighestModSeq

	// A sparse CHANGEDSINCE response contains only the changed flag.
	uid2 := state.UIDs[1]
	srv.SetSeen("INBOX", uint32(uid2), true)
	srv.ResetCommands()
	flags, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(flags.Existing) != 1 || !flags.Existing[uid2] || len(flags.Removed) != 0 || len(flags.Added) != 0 {
		t.Fatalf("sparse flag delta was mistaken for deletion: %+v", flags)
	}
	if flags.HighestModSeq <= state.HighestModSeq {
		t.Fatalf("modseq did not advance: %d -> %d", state.HighestModSeq, flags.HighestModSeq)
	}
	if srv.CommandCount("UID FETCH") == 0 || !strings.Contains(strings.Join(srv.Commands(), "\n"), "CHANGEDSINCE") {
		t.Fatalf("flag delta did not use CHANGEDSINCE: %v", srv.Commands())
	}
	if srv.CommandCount("UID SEARCH") == 0 {
		t.Fatalf("CONDSTORE path did not reconcile missing UIDs: %v", srv.Commands())
	}
	state.UIDNext, state.HighestModSeq = flags.UIDNext, flags.HighestModSeq

	// Expunging a UID produces no CHANGEDSINCE row; reliable UID reconciliation
	// must still report the deletion without inventing flag changes.
	uid3 := state.UIDs[2]
	if !srv.Expunge("INBOX", uint32(uid3)) {
		t.Fatal("failed to expunge fixture")
	}
	srv.ResetCommands()
	expunged, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(expunged.Removed) != 1 || expunged.Removed[0] != uid3 || len(expunged.Existing) != 0 || len(expunged.Added) != 0 {
		t.Fatalf("expunge reconciliation: %+v", expunged)
	}
	if srv.CommandCount("UID SEARCH") == 0 {
		t.Fatalf("expunge reconciliation skipped UID search: %v", srv.Commands())
	}
	state.UIDs = []mail.LocalID{state.UIDs[0], state.UIDs[1]}
	state.UIDNext, state.HighestModSeq = expunged.UIDNext, expunged.HighestModSeq

	// New UIDs arrive with a complete envelope, while existing UIDs remain cached.
	srv.Append("INBOX", imapmock.Message{
		Subject: "Fresh", From: "fresh@example.org", To: "user@example.org",
		Date: base.Add(4 * time.Hour), Raw: []byte("Subject: Fresh\r\n\r\nNew body"),
	})
	srv.ResetCommands()
	added, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(added.Added) != 1 || added.Added[0].Subject != "Fresh" || len(added.Removed) != 0 {
		t.Fatalf("new UID delta: %+v", added)
	}
	state.UIDs = append(state.UIDs, added.Added[0].UID)
	state.UIDNext, state.HighestModSeq = added.UIDNext, added.HighestModSeq

	// Changing UIDVALIDITY requests a full page and never merges old UIDs.
	srv.SetValidity("INBOX", 9001)
	srv.ResetCommands()
	invalid, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !invalid.Full || invalid.FullPage == nil || invalid.FullPage.Validity != 9001 || len(invalid.FullPage.Items) == 0 {
		t.Fatalf("UIDVALIDITY change did not return replacement page: %+v", invalid)
	}
	if strings.Contains(strings.Join(srv.Commands(), "\n"), "CHANGEDSINCE") {
		t.Fatalf("UIDVALIDITY fallback used old delta: %v", srv.Commands())
	}
	state = syncStateFromPage(*invalid.FullPage)

	// More new messages than one page also needs a full replacement page.
	srv.Append("INBOX", imapmock.Message{Subject: "Burst 1", Date: base.Add(5 * time.Hour), Raw: []byte("Subject: Burst 1\r\n\r\n")})
	srv.Append("INBOX", imapmock.Message{Subject: "Burst 2", Date: base.Add(6 * time.Hour), Raw: []byte("Subject: Burst 2\r\n\r\n")})
	burst, err := client.Sync(ctx, ac, "INBOX", state, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !burst.Full || burst.FullPage == nil || len(burst.FullPage.Items) != 1 || burst.FullPage.Items[0].Subject != "Burst 2" {
		t.Fatalf("burst fallback page: %+v", burst)
	}

	// QRESYNC is advertised but go-imap beta.10 exposes no QRESYNC command
	// API. The client must not fake ENABLE QRESYNC or consume VANISHED.
	all := strings.ToUpper(strings.Join(srv.Commands(), "\n"))
	if strings.Contains(all, "QRESYNC") || strings.Contains(all, "VANISHED") || strings.Contains(all, "ENABLE") || strings.Contains(all, "\nSELECT ") {
		t.Fatalf("unexpected QRESYNC or writable select command: %v", srv.Commands())
	}
}

func TestSyncFallbackWithoutUsableModSeq(t *testing.T) {
	for _, tc := range []struct {
		name        string
		caps        []string
		noModSeq    bool
		omitModSeq  bool
		wantCondOpt bool
	}{
		{name: "CONDSTORE not advertised", caps: []string{"IMAP4rev1"}},
		{name: "advertised CONDSTORE but NOMODSEQ", caps: []string{"IMAP4rev1", "CONDSTORE"}, noModSeq: true, wantCondOpt: true},
		{name: "CONDSTORE advertised but HIGHESTMODSEQ omitted", caps: []string{"IMAP4rev1", "CONDSTORE"}, omitModSeq: true, wantCondOpt: true},
		{name: "QRESYNC implies CONDSTORE but modseq is zero", caps: []string{"IMAP4rev1", "QRESYNC"}, noModSeq: true, wantCondOpt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, client, ac := mockIMAP(t, imapmock.Options{Caps: tc.caps, NoModSeq: tc.noModSeq, OmitModSeq: tc.omitModSeq})
			srv.CreateFolder("INBOX")
			srv.Append("INBOX", imapmock.Message{Subject: "One", From: "a@example.org", Date: time.Now(), Raw: []byte("Subject: One\r\n\r\n")})
			srv.Append("INBOX", imapmock.Message{Subject: "Two", From: "b@example.org", Date: time.Now(), Raw: []byte("Subject: Two\r\n\r\n")})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			page, err := client.ListPage(ctx, ac, "INBOX", 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			if page.HighestModSeq != 0 {
				t.Fatalf("fixture unexpectedly exposed HIGHESTMODSEQ: %+v", page)
			}
			state := syncStateFromPage(page)
			srv.SetSeen("INBOX", uint32(state.UIDs[0]), true)
			srv.Expunge("INBOX", uint32(state.UIDs[1]))
			srv.Append("INBOX", imapmock.Message{Subject: "Three", From: "c@example.org", Date: time.Now(), Raw: []byte("Subject: Three\r\n\r\n")})
			srv.ResetCommands()
			changes, err := client.Sync(ctx, ac, "INBOX", state, 100)
			if err != nil {
				t.Fatal(err)
			}
			if changes.HighestModSeq != 0 {
				t.Fatalf("fallback invented a modseq: %+v", changes)
			}
			if len(changes.Existing) != 1 || !changes.Existing[state.UIDs[0]] {
				t.Fatalf("full flag reconciliation missing changed UID: %+v", changes)
			}
			if len(changes.Removed) != 1 || changes.Removed[0] != state.UIDs[1] {
				t.Fatalf("full reconciliation missing expunge: %+v", changes)
			}
			if len(changes.Added) != 1 || changes.Added[0].Subject != "Three" {
				t.Fatalf("full reconciliation missing new UID: %+v", changes)
			}
			commands := strings.ToUpper(strings.Join(srv.Commands(), "\n"))
			if strings.Contains(commands, "CHANGEDSINCE") {
				t.Fatalf("fallback used CHANGEDSINCE without usable modseq: %v", srv.Commands())
			}
			hasCondOpt := strings.Contains(commands, "EXAMINE INBOX (CONDSTORE)")
			if hasCondOpt != tc.wantCondOpt {
				t.Fatalf("CONDSTORE option=%v want %v: %v", hasCondOpt, tc.wantCondOpt, srv.Commands())
			}
		})
	}
}

func TestSyncFailureDoesNotReportBaselineAdvance(t *testing.T) {
	srv, client, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1", "CONDSTORE"}})
	srv.CreateFolder("INBOX")
	srv.Append("INBOX", imapmock.Message{Subject: "One", Date: time.Now(), Raw: []byte("Subject: One\r\n\r\n")})
	srv.Append("INBOX", imapmock.Message{Subject: "Two", Date: time.Now(), Raw: []byte("Subject: Two\r\n\r\n")})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	page, err := client.ListPage(ctx, ac, "INBOX", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	state := syncStateFromPage(page)
	srv.SetSeen("INBOX", uint32(state.UIDs[0]), true)
	// Fail the UID reconciliation after CHANGEDSINCE succeeded. The caller
	// gets an error and must keep the previous persisted baseline.
	srv.FailNext("UID SEARCH", 1)
	changes, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err == nil {
		t.Fatalf("expected injected failure, got %+v", changes)
	}
	if state.HighestModSeq != page.HighestModSeq || state.UIDNext != page.UIDNext {
		t.Fatalf("caller baseline mutated on failed sync: %+v", state)
	}
	retry, err := client.Sync(ctx, ac, "INBOX", state, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !retry.Existing[state.UIDs[0]] || retry.HighestModSeq <= state.HighestModSeq {
		t.Fatalf("retry did not complete the delta: %+v", retry)
	}
}

func TestSessionIdlePrefetchUsesOneReadOnlyConnection(t *testing.T) {
	srv, client, ac := mockIMAP(t, imapmock.Options{Caps: []string{"IMAP4rev1", "IDLE"}})
	srv.CreateFolder("INBOX")
	raw := []byte("From: sender@example.org\r\nTo: user@example.org\r\nSubject: Body peek\r\nContent-Type: text/plain\r\n\r\nSynthetic body")
	srv.Append("INBOX", imapmock.Message{Subject: "Body peek", From: "sender@example.org", To: "user@example.org", Date: time.Now(), Raw: raw})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := client.NewSession(ctx, ac)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err := session.SelectReadOnly(ctx, "INBOX"); err != nil {
		t.Fatal(err)
	}
	wake := make(chan struct{})
	type idleResult struct {
		event bool
		err   error
	}
	done := make(chan idleResult, 1)
	go func() {
		event, err := session.Idle(ctx, wake, 5*time.Second)
		done <- idleResult{event, err}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for srv.IdleCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.IdleCount() == 0 {
		t.Fatal("IDLE did not start")
	}
	srv.Append("INBOX", imapmock.Message{Subject: "Pushed", Date: time.Now(), Raw: []byte("Subject: Pushed\r\n\r\n")})
	srv.PushExists("INBOX")
	select {
	case res := <-done:
		if res.err != nil || !res.event {
			t.Fatalf("IDLE result event=%v err=%v", res.event, res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("IDLE did not wake on EXISTS")
	}
	items, err := client.List(ctx, ac, "INBOX", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var target mail.Summary
	for _, item := range items {
		if item.Subject == "Body peek" {
			target = item
		}
	}
	var got []byte
	if err = session.Prefetch(ctx, "INBOX", []mail.Summary{target}, func(_ mail.Summary, raw []byte) error {
		got = append([]byte(nil), raw...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("prefetched body changed: %q", got)
	}
	if srv.CommandCount("LOGIN") != 2 {
		// One login for the transient List call above and one for the shared session.
		t.Fatalf("unexpected login count: %v", srv.Commands())
	}
	for _, cmd := range srv.Commands() {
		upper := strings.ToUpper(cmd)
		if strings.HasPrefix(upper, "SELECT ") || strings.HasPrefix(upper, "UID STORE") || strings.HasPrefix(upper, "STORE ") {
			t.Fatalf("read-only session issued mutating command: %s", cmd)
		}
		if strings.Contains(upper, "FETCH") && strings.Contains(upper, "BODY[") && !strings.Contains(upper, "BODY.PEEK[") {
			t.Fatalf("prefetch did not use BODY.PEEK: %s", cmd)
		}
	}
	for _, msg := range srv.Messages("INBOX") {
		if strings.EqualFold(msg.Subject, "Body peek") && len(msg.Flags) != 0 {
			t.Fatalf("prefetch changed flags: %+v", msg)
		}
	}
}

func TestSessionStatusAndListStatus(t *testing.T) {
	srv, client, ac := mockIMAP(t, imapmock.Options{Caps: []string{
		"IMAP4rev1", "CONDSTORE", "LIST-STATUS",
	}})
	srv.CreateFolder("INBOX")
	srv.CreateFolder("Archive")
	srv.Append("INBOX", imapmock.Message{Subject: "One", Raw: []byte("Subject: One\r\n\r\n")})
	u2 := srv.Append("INBOX", imapmock.Message{Subject: "Two", Raw: []byte("Subject: Two\r\n\r\n")})
	srv.SetSeen("INBOX", u2, true)
	srv.Append("Archive", imapmock.Message{Subject: "Arc", Raw: []byte("Subject: Arc\r\n\r\n")})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	session, err := client.NewSession(ctx, ac)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if !session.SupportsCondStore() {
		t.Fatal("CONDSTORE capability not visible on session")
	}
	status, err := session.Status(ctx, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if status.Validity == 0 || status.UIDNext != 3 || status.NumMessages != 2 || status.NumUnseen != 1 || status.HighestModSeq == 0 {
		t.Fatalf("wrong STATUS result: %+v", status)
	}
	srv.ResetCommands()
	folders, statuses, combined, err := session.FoldersWithStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !combined || len(folders) != 2 || len(statuses) != 2 {
		t.Fatalf("LIST-STATUS did not return combined metadata: folders=%+v statuses=%+v combined=%v", folders, statuses, combined)
	}
	if st := statuses["INBOX"]; st.UIDNext != 3 || st.NumMessages != 2 || st.NumUnseen != 1 || st.HighestModSeq != status.HighestModSeq {
		t.Fatalf("LIST-STATUS INBOX mismatch: %+v", st)
	}
	if st := statuses["Archive"]; st.UIDNext != 2 || st.NumMessages != 1 || st.HighestModSeq == 0 {
		t.Fatalf("LIST-STATUS Archive mismatch: %+v", st)
	}
	commands := strings.ToUpper(strings.Join(srv.Commands(), "\n"))
	if srv.CommandCount("LIST") != 1 || !strings.Contains(commands, "STATUS") || strings.Contains(commands, "\nSTATUS ") {
		t.Fatalf("expected one combined LIST-STATUS command, got %v", srv.Commands())
	}
}
