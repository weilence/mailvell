package mailcore

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
)

func needsIMAPID(host string) bool {
	switch strings.ToLower(host) {
	case "imap.163.com", "imap.126.com", "imap.yeah.net":
		return true
	}
	return false
}

type greetedConn struct {
	net.Conn
	reader io.Reader
}

func (c *greetedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

// NetEase requires the client ID before EXAMINE. go-imap beta.10's
// ID decoder calls ExpectNIL before parsing a list, poisoning the decoder
// on a non-NIL response. Complete this exchange on the verified TLS
// connection and replay the original greeting to go-imap. Never filter
// subsequent traffic (including message literals).
func identifyNetEase(conn net.Conn) (net.Conn, error) {
	r := bufio.NewReaderSize(conn, 16<<10)
	greeting, err := r.ReadSlice('\n')
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(bytes.ToUpper(greeting), []byte("* OK ")) {
		return nil, errors.New("unexpected IMAP greeting")
	}
	initial := bytes.Clone(greeting)
	if _, err = io.WriteString(conn, "MV1 ID (\"name\" \"Mailvell\" \"version\" \"0.1.0\")\r\n"); err != nil {
		return nil, err
	}
	for range 8 {
		line, err := r.ReadSlice('\n')
		if err != nil {
			return nil, err
		}
		fields := bytes.Fields(line)
		if len(fields) < 2 {
			break
		}
		if string(fields[0]) == "*" && bytes.EqualFold(fields[1], []byte("ID")) {
			continue
		}
		if string(fields[0]) == "MV1" && bytes.EqualFold(fields[1], []byte("OK")) {
			return &greetedConn{Conn: conn, reader: io.MultiReader(bytes.NewReader(initial), r)}, nil
		}
		break
	}
	return nil, errors.New("NetEase IMAP client ID not accepted")
}
