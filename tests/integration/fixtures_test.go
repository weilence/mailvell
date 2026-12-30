package integration_test

import (
	"context"
	"crypto/tls"
	"net"
	"testing"
	"time"

	"github.com/weilence/mailvell/internal/account"
	"github.com/weilence/mailvell/internal/mail/operations"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/storage"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/smtpmock"
)

// withOperations recreates the queue and disk handles on each call. Only the
// loopback server and the test's temporary directory survive a restart.
func withOperations(t *testing.T, dir string, ac account.Account, client mc.Client, run func(*storage.Cache, *operations.Service)) {
	t.Helper()
	disk, err := storage.Open(dir, testutil.Keys)
	if err != nil {
		t.Fatal(err)
	}
	service := operations.New(operations.Options{
		Config: mc.Config{Accounts: []account.Account{ac}},
		Cache:  func() *storage.Cache { return disk },
		Client: func() mc.Client { return client },
	})
	defer func() {
		service.Stop()
		if err := disk.Close(); err != nil {
			t.Error(err)
		}
	}()
	run(disk, service)
}

func mailbox(t *testing.T, srv *imapmock.Memory) (account.Account, mc.Client) {
	t.Helper()
	days := 0
	ac := account.Account{ID: "local", Email: "alias@example.net", Incoming: endpoint(t, srv.Addr, "user", false), OfflineDays: &days}
	client := mc.Client{Roots: srv.Roots, Secrets: testutil.Secrets{account.AccountSecret(ac.ID): "test", account.IdentitySecret(ac.ID): "out"}}
	return ac, client
}

func deadline(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func endpoint(t *testing.T, addr, user string, start bool) account.Endpoint {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	ep := account.Endpoint{Host: host, Port: port, Username: user, Security: "TLS"}
	if start {
		ep.Security = "STARTTLS"
	}
	return ep
}

func smtpSink(t *testing.T, cfg *tls.Config, start bool, password string) (account.Endpoint, <-chan string) {
	t.Helper()
	addr, got := smtpmock.Start(t, cfg, start, password, "alias@example.net")
	return endpoint(t, addr, "relay", start), got
}
