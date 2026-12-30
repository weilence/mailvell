package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/weilence/mailvell/internal/mail"
)

type record struct {
	Body       *string         `json:"body,omitempty"`
	Truncated  *bool           `json:"truncated,omitempty"`
	NextOffset *int            `json:"next_offset,omitempty"`
	ID         string          `json:"id"`
	Account    string          `json:"account,omitempty"`
	Email      string          `json:"email,omitempty"`
	Name       string          `json:"name,omitempty"`
	Role       mail.FolderRole `json:"role,omitempty"`
	From       string          `json:"from,omitempty"`
	Subject    string          `json:"subject,omitempty"`
	Date       string          `json:"date,omitempty"`
	Unread     *bool           `json:"unread,omitempty"`
}

type page struct {
	Items []record `json:"items"`
	Next  *string  `json:"next_cursor"`
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
}

func (p page) write(out io.Writer, machine bool) error {
	if machine {
		if len(p.Items) == 1 && p.Items[0].Body != nil {
			return json.NewEncoder(out).Encode(p.Items[0])
		}
		return json.NewEncoder(out).Encode(p)
	}
	for _, r := range p.Items {
		fields := []string{r.ID, r.Account, r.Email, r.Name, string(r.Role), r.Date, r.From, r.Subject}
		fields = slices.DeleteFunc(fields, func(s string) bool { return s == "" })
		if _, err := fmt.Fprintln(out, clean(strings.Join(fields, "  "))); err != nil {
			return err
		}
		if r.Body != nil {
			for _, line := range strings.Split(*r.Body, "\n") {
				if _, err := fmt.Fprintln(out, clean(line)); err != nil {
					return err
				}
			}
			if r.NextOffset != nil {
				_, err := fmt.Fprintln(out, "继续阅读 --offset", *r.NextOffset)
				return err
			}
		}
	}
	if p.Next != nil {
		_, err := fmt.Fprintln(out, "下一页 --cursor", *p.Next)
		return err
	}
	return nil
}
