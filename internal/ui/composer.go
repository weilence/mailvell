package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
)

const ChooseSenderLabel = "请选择发件身份"

// ComposerWindow is the small native window surface a compose editor uses.
// *mygo.Window implements it; the application adapter keeps the same shape
// for tests and for the window lifecycle it owns.
type ComposerWindow interface {
	Minimize()
	Close()
	IsDestroyed() bool
}

// Composer holds the reactive fields and window state of one compose editor.
// Its local-draft lifecycle belongs to internal/mail/drafts; the application keeps
// the owning composer record through Owner.
type Composer struct {
	Owner any

	From, To, Cc, Bcc, Subject, Body *ui.Signal[string]
	CcOpen                           *ui.Signal[bool]
	Attachments                      *ui.Signal[*[]mail.Attachment]
	Sending                          *ui.Signal[bool]
	Failure                          *ui.Signal[string]
	Confirming                       *ui.Signal[bool]
	SaveError                        *ui.Signal[string]
	RecoveryInfo                     *ui.Signal[string]

	Labels          []string
	Mode            string
	Inline          bool
	Recovered       bool
	Target          Key
	IdentityWarning string
	Context         *ui.Context
	Window          ComposerWindow
}

func NewComposer(mode string, labels []string, d mail.Draft, files []mail.Attachment, inline bool) *Composer {
	current := append([]mail.Attachment(nil), files...)
	from := ""
	if len(labels) > 0 {
		from = labels[0]
	}
	return &Composer{
		From:         ui.NewSignal(from),
		To:           ui.NewSignal(d.To),
		Cc:           ui.NewSignal(d.Cc),
		Bcc:          ui.NewSignal(d.Bcc),
		Subject:      ui.NewSignal(d.Subject),
		Body:         ui.NewSignal(d.Body),
		CcOpen:       ui.NewSignal(strings.TrimSpace(d.Cc) != "" || strings.TrimSpace(d.Bcc) != ""),
		Attachments:  ui.NewSignal(&current),
		Sending:      ui.NewSignal(false),
		Failure:      ui.NewSignal(""),
		Confirming:   ui.NewSignal(false),
		SaveError:    ui.NewSignal(""),
		RecoveryInfo: ui.NewSignal(""),
		Labels:       labels,
		Mode:         mode,
		Inline:       inline,
	}
}

func (c *Composer) WindowTitle() string {
	mode := c.Mode
	if mode == "" {
		mode = "写邮件"
	}
	if c.Recovered {
		return "恢复草稿 · " + mode
	}
	return mode
}

func (c *Composer) SenderIndex(label string) int {
	for j, l := range c.Labels {
		if l == label {
			return j
		}
	}
	return -1
}

func (c *Composer) IdentityIssueValue(from string) string {
	if c.SenderIndex(from) >= 0 {
		return ""
	}
	if c.IdentityWarning != "" {
		return c.IdentityWarning
	}
	return "请选择有效的发件身份。"
}

func (c *Composer) IdentityIssue() string {
	return c.IdentityIssueValue(c.From.Get())
}
