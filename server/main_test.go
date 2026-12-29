package main

import (
	"bufio"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/aswin-c123/issue-pilot/server/internal/store"
)

type waiting []store.Mail

func (w waiting) TakeMail(context.Context) ([]store.Mail, error) { return w, nil }

// A small pretend mail server. No email leaves this PC.
func TestMailer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		c.Write([]byte("220 hello\r\n"))
		var all strings.Builder
		data := false
		for in := bufio.NewScanner(c); in.Scan(); {
			line := in.Text()
			all.WriteString(line + "\n")
			switch {
			case data && line != ".":
			case data:
				data = false
				c.Write([]byte("250 ok\r\n"))
			case line == "DATA":
				data = true
				c.Write([]byte("354 go on\r\n"))
			case line == "QUIT":
				c.Write([]byte("221 bye\r\n"))
				got <- all.String()
				return
			default:
				c.Write([]byte("250 ok\r\n"))
			}
		}
	}()
	host, port, _ := net.SplitHostPort(l.Addr().String())
	t.Setenv("SMTP_PORT", port)
	t.Setenv("SMTP_USER", "")
	t.Setenv("SMTP_FROM", "pilot@example.com")
	mailer(waiting{{ID: 1, Email: "meera@example.com", Title: "Ready\r\nBcc: other@example.com", Body: "Café total"}}, host, "https://pilot.example.com")(context.Background())
	select {
	case text := <-got:
		for _, want := range []string{"RCPT TO:<meera@example.com>", "From: IssuePilot <pilot@example.com>", "Café total", "https://pilot.example.com"} {
			if !strings.Contains(text, want) {
				t.Errorf("missing %q in:\n%s", want, text)
			}
		}
		if strings.Contains(text, "\nBcc:") {
			t.Error("a title could add its own mail headers")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no email arrived")
	}
}
