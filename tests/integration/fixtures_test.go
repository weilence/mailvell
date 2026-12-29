package integration_test

import (
	"context"
	"crypto/tls"
	"net"

	"testing"
	"time"

	"github.com/weilence/mailvell/internal/mail/operations"
	"github.com/weilence/mailvell/internal/mailcache"
	mc "github.com/weilence/mailvell/internal/mailcore"
	"github.com/weilence/mailvell/internal/testutil"
	"github.com/weilence/mailvell/internal/testutil/imapmock"
	"github.com/weilence/mailvell/internal/testutil/smtpmock"
)

// withOperations recreates the queue and disk handles on each call. Only the
// loopback server and the test's temporary directory survive a restart.
func withOperations(t *testing.T, dir string, ac mc.Account, client mc.Client, run func(*mailcache.Cache, *operations.Service)) {
	t.Helper()
	disk, err := mailcache.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	service := operations.New(operations.Options{
		Config: mc.Config{Accounts: []mc.Account{ac}},
		Cache:  func() *mailcache.Cache { return disk },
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

func mailbox(t *testing.T, srv *imapmock.Memory) (mc.Account, mc.Client) {
	t.Helper()
	days := 0
	ac := mc.Account{ID: "local", Email: "alias@example.net", Incoming: endpoint(t, srv.Addr, "user", false), OfflineDays: &days}
	client := mc.Client{Roots: srv.Roots, Secrets: testutil.Secrets{mc.AccountSecret(ac.ID): "test", mc.IdentitySecret(ac.ID): "out"}}
	return ac, client
}

func deadline(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func endpoint(t *testing.T, addr, user string, start bool) mc.Endpoint {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	ep := mc.Endpoint{Host: host, Port: port, Username: user, Security: "TLS"}
	if start {
		ep.Security = "STARTTLS"
	}
	return ep
}

func smtpSink(t *testing.T, cfg *tls.Config, start bool, password string) (mc.Endpoint, <-chan string) {
	t.Helper()
	addr, got := smtpmock.Start(t, cfg, start, password, "alias@example.net")
	return endpoint(t, addr, "relay", start), got
}
