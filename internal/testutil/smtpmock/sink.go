// Package smtpmock provides a one-shot local SMTP submission server.
package smtpmock

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

// Start accepts a single TLS or STARTTLS session. The channel closes without
// a message for a login probe and yields the wire message for a submission.
func Start(t testing.TB, cfg *tls.Config, start bool, password, sender string) (string, <-chan string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if !start {
		l = tls.NewListener(l, cfg)
	}
	got := make(chan string, 1)
	go func() {
		defer close(got)
		defer l.Close()
		c, e := l.Accept()
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(5 * time.Second))
		r := textproto.NewReader(bufio.NewReader(c))
		fmt.Fprint(c, "220 localhost\r\n")
		for {
			line, e := r.ReadLine()
			if e != nil {
				return
			}
			if start {
				switch {
				case strings.HasPrefix(line, "EHLO"):
					fmt.Fprint(c, "250-localhost\r\n250 STARTTLS\r\n")
				case line == "STARTTLS":
					fmt.Fprint(c, "220 ready\r\n")
					c = tls.Server(c, cfg)
					r = textproto.NewReader(bufio.NewReader(c))
					start = false
				default:
					return
				}
				continue
			}
			switch {
			case strings.HasPrefix(line, "EHLO"):
				fmt.Fprint(c, "250-localhost\r\n250 AUTH PLAIN\r\n")
			case line == "AUTH PLAIN "+base64.StdEncoding.EncodeToString([]byte("\x00relay\x00"+password)):
				fmt.Fprint(c, "235 OK\r\n")
			case strings.HasPrefix(line, "MAIL FROM:<"+sender+">"), strings.HasPrefix(line, "RCPT TO:"):
				fmt.Fprint(c, "250 OK\r\n")
			case line == "DATA":
				fmt.Fprint(c, "354 go\r\n")
				raw, e := r.ReadDotBytes()
				if e != nil {
					return
				}
				got <- string(raw)
				fmt.Fprint(c, "250 accepted\r\n")
				return // close before QUIT
			default:
				fmt.Fprint(c, "550 unexpected\r\n")
				return
			}
		}
	}()
	return l.Addr().String(), got
}
