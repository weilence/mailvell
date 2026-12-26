package mailcore

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestNetEaseID(t *testing.T) {
	const greeting = "* OK IMAP4 ready\r\n"
	for _, tc := range []struct {
		name, reply string
		ok          bool
	}{
		{"list", "* ID (\"name\" \"Server\" \"version\" \"1\")\r\nMV1 OK ID done\r\n", true},
		{"nil", "* ID NIL\r\nMV1 OK ID done\r\n", true},
		{"rejected", "MV1 NO denied\r\n", false},
		{"wrong tag", "Other OK done\r\n", false},
		{"bye", "* BYE closing\r\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			client.SetDeadline(time.Now().Add(2 * time.Second))
			const tail = "* ID (\"name\" \"preserve subsequent bytes\")\r\n"
			go func() {
				defer server.Close()
				io.WriteString(server, greeting)
				cmd, _ := bufio.NewReader(server).ReadString('\n')
				if !strings.HasPrefix(cmd, "MV1 ID (\"name\" \"Mailvell\"") {
					return
				}
				io.WriteString(server, tc.reply+tail)
			}()
			stream, err := identifyNetEase(client)
			if !tc.ok {
				if err == nil {
					t.Fatal("invalid greeting exchange accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(stream)
			if err != nil || string(b) != greeting+tail {
				t.Fatal("lost or altered buffered bytes", err)
			}
		})
	}
	if needsIMAPID("imap.163.com.invalid") || !needsIMAPID("IMAP.163.COM") {
		t.Fatal("unexpected provider match")
	}
}
