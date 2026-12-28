package imapmock

import "time"

func RawMessage(subject, body string) []byte {
	return []byte("From: sender@example.org\r\nTo: user@example.org\r\nSubject: " + subject +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + body)
}

func NewMessage(subject, body string) Message {
	return Message{
		Subject: subject, From: "sender@example.org", To: "user@example.org",
		Date: time.Now(), Raw: RawMessage(subject, body),
	}
}
