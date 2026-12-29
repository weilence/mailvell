package mailcore

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/weilence/mailvell/internal/mailauth"
)

type Folder struct {
	AccountView bool `json:"AccountView,omitempty"`
	Label       bool
	NoMove      bool
	Display     string
	Unseen      uint32 `json:"-"`
	CountKnown  bool   `json:"-"`
	Name        string // Stable remote ID or IMAP path, never a translated label.
	Selectable  bool
	ParentID    string // Parent's Name, empty at the root.
	Role        FolderRole
}

type Summary struct {
	IMAP                                              *IMAPLocation `json:",omitempty"`
	Labels                                            string        // space-separated opaque label IDs, never display names
	RemoteID, RemoteThread                            string
	ReceivedAt                                        int64
	Cached                                            bool   `json:"-"`
	Preview                                           string `json:"-"`
	HasAttachments                                    bool   `json:"-"`
	UID                                               LocalID
	Validity                                          uint32
	Parent, To, Cc, Subject, From, ReplyTo, MessageID string
	Thread                                            ThreadHeaders
	Headers                                           MessageHeaders
	Date                                              time.Time
	Seen                                              bool
	Size                                              int64
}

type Message struct {
	RemoteImagesAllowed bool
	Raw                 []byte
	Summary             Summary
	Body                string
	HTML                string
	InlineImages        map[string][]byte
	Attachments         []Attachment
}

type Client struct {
	IDs     RemoteIDs
	OAuth   *mailauth.Manager
	Secrets SecretStore
	Roots   *x509.CertPool
}

var (
	ErrMailboxChanged      = errors.New("mailbox UIDVALIDITY changed")
	ErrUnsupportedMove     = errors.New("server lacks safe MOVE or UIDPLUS")
	ErrFolderMissing       = errors.New("target folder does not exist")
	ErrSourceFolderMissing = errors.New("source folder does not exist")
	ErrInvalidTarget       = errors.New("invalid message target")
	ErrAuthFailed          = errors.New("authentication failed")
	ErrIdleUnsupported     = errors.New("server does not advertise IDLE")
	ErrPrefetchYield       = errors.New("prefetch yielded to higher-priority work")
)

// PermanentError marks an operation that retrying the same target cannot fix.
// Other errors are treated as transient by the offline operation queue.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }
func IsPermanent(err error) bool {
	var p *PermanentError
	return errors.As(err, &p)
}
func permanent(err error) error { return &PermanentError{Err: err} }

// commandError classifies definite IMAP refusals; a generic NO, a transport
// error or a timeout stays transient so the queued intent can be retried.
func commandError(err error) error {
	if err == nil || IsPermanent(err) {
		return err
	}
	var e *imap.Error
	if errors.As(err, &e) {
		if e.Type == imap.StatusResponseTypeBad {
			return permanent(err)
		}
		switch e.Code {
		case imap.ResponseCodeAuthenticationFailed, imap.ResponseCodeAuthorizationFailed,
			imap.ResponseCodeNoPerm, imap.ResponseCodeNonExistent, imap.ResponseCodeTryCreate,
			imap.ResponseCodeAlreadyExists:
			return permanent(err)
		}
	}
	return err
}

func missingFolder(err error) bool {
	var e *imap.Error
	return errors.As(err, &e) && (e.Code == imap.ResponseCodeNonExistent || e.Code == imap.ResponseCodeTryCreate)
}

func (c Client) connect(ctx context.Context, a Account) (*imapclient.Client, error) {
	if a.Protocol() != IMAP {
		return nil, ErrInvalidTarget
	}
	if err := a.Incoming.Validate(); err != nil {
		return nil, err
	}
	secret, err := c.credentials(ctx, a.Grant, a.Incoming, true, a.secretKey())
	if err != nil {
		return nil, err
	}
	return c.loginIMAP(ctx, a.Incoming, secret, nil, false)
}

func (c Client) loginIMAP(ctx context.Context, ep Endpoint, auth login, handler *imapclient.UnilateralDataHandler, persistent bool) (*imapclient.Client, error) {
	conn, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", ep.Address())
	if err != nil {
		return nil, err
	}
	if persistent {
		conn = guardLifetime(ctx, conn)
	} else {
		conn = guard(ctx, conn)
	}
	opts := &imapclient.Options{
		TLSConfig:             &tls.Config{RootCAs: c.Roots, ServerName: ep.Host, MinVersion: tls.VersionTLS12},
		UnilateralDataHandler: handler,
	}
	var cl *imapclient.Client
	if ep.Security == "TLS" {
		tc := tls.Client(conn, opts.TLSConfig)
		if err = tc.HandshakeContext(ctx); err == nil {
			var stream net.Conn = tc
			if needsIMAPID(ep.Host) {
				stream, err = identifyNetEase(tc)
				if err != nil {
					conn.Close()
					return nil, err
				}
			}
			cl = imapclient.New(stream, opts)
		}
	} else {
		cl, err = imapclient.NewStartTLS(conn, opts)
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	if auth.oauth {
		err = cl.Authenticate(xoauth2{ep.Username, auth.secret})
		if err != nil {
			cl.Close()
			return nil, fmt.Errorf("%w: IMAP 授权失败，请检查权限或重新授权", ErrAuthFailed)
		}
	} else if err = cl.Login(ep.Username, auth.secret).Wait(); err != nil {
		cl.Close()
		var e *imap.Error
		if errors.As(err, &e) && (e.Code == imap.ResponseCodeAuthenticationFailed || e.Code == imap.ResponseCodeAuthorizationFailed) {
			return nil, permanent(fmt.Errorf("%w: %v", ErrAuthFailed, err))
		}
		return nil, err
	}
	return cl, nil
}

// Session is one authenticated, persistent IMAP connection. All methods that
// inspect mailbox state use EXAMINE and therefore never alter read state.
type Session struct {
	gm       *gmailReader
	host     string
	client   *imapclient.Client
	events   chan struct{}
	close    sync.Once
	selected string
	lifetime context.Context
}

// NewSession opens one persistent read-only session. The supplied context
// owns the transport lifetime; invalidating it closes the connection.
func (c Client) NewSession(ctx context.Context, a Account) (*Session, error) {
	if a.Protocol() != IMAP {
		return nil, ErrInvalidTarget
	}
	if err := a.Incoming.Validate(); err != nil {
		return nil, err
	}
	secret, err := c.credentials(ctx, a.Grant, a.Incoming, true, a.secretKey())
	if err != nil {
		return nil, err
	}
	events := make(chan struct{}, 1)
	signal := func() {
		select {
		case events <- struct{}{}:
		default:
		}
	}
	handler := &imapclient.UnilateralDataHandler{
		Expunge: func(uint32) { signal() },
		Fetch:   func(*imapclient.FetchMessageData) { signal() },
		Mailbox: func(d *imapclient.UnilateralDataMailbox) {
			if d != nil && (d.NumMessages != nil || d.Flags != nil || d.PermanentFlags != nil) {
				signal()
			}
		},
	}
	cl, err := c.loginIMAP(ctx, a.Incoming, secret, handler, true)
	if err != nil {
		return nil, err
	}
	s := &Session{host: a.Incoming.Host, client: cl, events: events, lifetime: ctx}
	if cl.Caps().Has(gmailExt) {
		s.gm = &gmailReader{client: c, account: a}
	}
	return s, nil
}

// Close terminates the session transport. It is safe to call more than once.
func (s *Session) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	var err error
	s.close.Do(func() {
		if s.gm != nil {
			s.gm.close()
		}
		err = s.client.Close()
	})
	return err
}

// run closes the transport if ctx is cancelled while an IMAP command is
// blocked. A cancelled command therefore cannot leave a wedged session behind.
func (s *Session) run(ctx context.Context, fn func() error) error {
	stop := context.AfterFunc(ctx, func() { s.client.Close() })
	err := fn()
	stop()
	return err
}

func (s *Session) examineLocked(folder string) (*imap.SelectData, error) {
	opts := &imap.SelectOptions{ReadOnly: true}
	if s.client.Caps().Has(imap.CapCondStore) {
		opts.CondStore = true
	}
	sel, err := s.client.Select(folder, opts).Wait()
	if err == nil {
		s.selected = folder
	}
	return sel, err
}

// Selected returns the mailbox currently opened by this session, if any.
func (s *Session) Selected() string {
	if s == nil {
		return ""
	}
	return s.selected
}

// SupportsIdle reports whether the server advertised IDLE for this session.
func (s *Session) SupportsIdle() bool {
	return s != nil && s.client.Caps().Has(imap.CapIdle)
}

// SupportsCondStore reports whether the server advertised CONDSTORE for this
// session. QRESYNC implies it through the library's capability set.
func (s *Session) SupportsCondStore() bool {
	return s != nil && s.client.Caps().Has(imap.CapCondStore)
}

// TakePendingEvent consumes one coalesced unsolicited server event, if any.
// The worker uses this to turn an event observed during prefetch into an
// INBOX refresh before resuming prefetch.
func (s *Session) TakePendingEvent() bool {
	if s == nil {
		return false
	}
	select {
	case <-s.events:
		return true
	default:
		return false
	}
}

// The IMAP library manages its own deadlines. Closing the transport also
// interrupts greeting, STARTTLS and commands blocked waiting for a reply.
type guarded struct {
	net.Conn
	cancel context.CancelFunc
	stop   func() bool
}

func (g *guarded) Close() error { g.stop(); g.cancel(); return g.Conn.Close() }
func guard(ctx context.Context, c net.Conn) net.Conn {
	return guardConn(ctx, c, 90*time.Second)
}

func guardLifetime(ctx context.Context, c net.Conn) net.Conn {
	return guardConn(ctx, c, 0)
}

func guardConn(ctx context.Context, c net.Conn, timeout time.Duration) net.Conn {
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	return &guarded{c, cancel, context.AfterFunc(ctx, func() { c.Close() })}
}
