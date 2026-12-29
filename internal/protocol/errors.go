package protocol

import "errors"

var (
	ErrMailboxChanged      = errors.New("mailbox UIDVALIDITY changed")
	ErrUnsupportedMove     = errors.New("server lacks safe MOVE or UIDPLUS")
	ErrFolderMissing       = errors.New("target folder does not exist")
	ErrSourceFolderMissing = errors.New("source folder does not exist")
	ErrInvalidTarget       = errors.New("invalid message target")
	ErrAuthFailed          = errors.New("authentication failed")
	ErrIdleRejected        = errors.New("server rejected IDLE")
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
func Permanent(err error) error { return &PermanentError{Err: err} }
