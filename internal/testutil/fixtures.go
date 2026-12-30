// Package testutil provides isolated fixtures for Mailvell tests.
package testutil

import (
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"

	"github.com/weilence/mailvell/internal/vault"
)

// Keys lets temporary stores reopen within a test process without a system keyring.
var Keys = vault.Ephemeral()

// Secrets is a per-test keyring. Populate it before starting background readers.
type Secrets map[string]string

func (s Secrets) Get(k string) (string, error) { return s[k], nil }
func (s Secrets) Set(k, v string) error        { s[k] = v; return nil }
func (s Secrets) Delete(k string) error        { delete(s, k); return nil }

// TLS returns a loopback server certificate and its matching client trust pool.
func TLS() (*tls.Config, *x509.CertPool) {
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	return &tls.Config{Certificates: cert.TLS.Certificates}, roots
}
