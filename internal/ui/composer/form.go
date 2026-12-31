package composer

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/weilence/mailvell/internal/mail"
)

const ChooseSenderLabel = "请选择发件身份"

// Form holds the reactive fields of one compose editor.
type Form struct {
	From, To, Cc, Bcc, Subject, Body *ui.Signal[string]
	Quote                            *ui.Signal[string]
	CcOpen                           *ui.Signal[bool]
	Attachments                      *ui.Signal[*[]mail.Attachment]
	Sending                          *ui.Signal[bool]
	Failure                          *ui.Signal[string]
	Confirming                       *ui.Signal[bool]
	SaveError                        *ui.Signal[string]
	RecoveryInfo                     *ui.Signal[string]

	Labels          *ui.Signal[[]string]
	Mode            string
	Inline          bool
	Recovered       bool
	IdentityWarning string
}

func New(mode string, labels []string, d mail.Draft, files []mail.Attachment, inline bool) *Form {
	var quote string
	if inline {
		quote, d.Body = d.Body, ""
	}
	current := append([]mail.Attachment(nil), files...)
	from := ""
	if len(labels) > 0 {
		from = labels[0]
	}
	return &Form{
		From:         ui.NewSignal(from),
		To:           ui.NewSignal(d.To),
		Cc:           ui.NewSignal(d.Cc),
		Bcc:          ui.NewSignal(d.Bcc),
		Subject:      ui.NewSignal(d.Subject),
		Body:         ui.NewSignal(d.Body),
		Quote:        ui.NewSignal(quote),
		CcOpen:       ui.NewSignal(strings.TrimSpace(d.Cc) != "" || strings.TrimSpace(d.Bcc) != ""),
		Attachments:  ui.NewSignal(&current),
		Sending:      ui.NewSignal(false),
		Failure:      ui.NewSignal(""),
		Confirming:   ui.NewSignal(false),
		SaveError:    ui.NewSignal(""),
		RecoveryInfo: ui.NewSignal(""),
		Labels:       ui.NewSignalFunc(labels, slices.Equal[[]string]),
		Mode:         mode,
		Inline:       inline,
	}
}

func (c *Form) WindowTitle() string {
	mode := c.Mode
	if mode == "" {
		mode = "写邮件"
	}
	if c.Recovered {
		return "恢复草稿 · " + mode
	}
	return mode
}

func (c *Form) SenderIndex(label string) int {
	for j, l := range c.Labels.Peek() {
		if l == label {
			return j
		}
	}
	return -1
}

func (c *Form) IdentityIssueValue(from string) string {
	if c.SenderIndex(from) >= 0 {
		return ""
	}
	if c.IdentityWarning != "" {
		return c.IdentityWarning
	}
	return "请选择有效的发件身份。"
}

func (c *Form) IdentityIssue() string {
	return c.IdentityIssueValue(c.From.Get())
}

// The draft and the outgoing message contain exactly the same text, whether
// the quoted section is currently visible in the editor or not.
func (c *Form) MessageText() string { return c.Body.Peek() + c.Quote.Peek() }
