package message

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/infra/config"
	"go.mau.fi/whatsmeow"
	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

func replyRecorder(replies *[]string) *Message {
	return &Message{Reply: func(_ context.Context, text string, _ ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		*replies = append(*replies, text)
		return whatsmeow.SendResponse{}, nil
	}}
}

type statusError struct{ detail string }

func (e *statusError) Error() string     { return e.detail }
func (e *statusError) LogReason() string { return "HTTP 503" }

func TestFailRepliesAndRecordsTheReason(t *testing.T) {
	const secret = "https://cdn.example/x?token=rahasia"
	cause := fmt.Errorf("ambil %s: %w", secret, &statusError{detail: secret})
	for name, tc := range map[string]struct {
		run         func(*Message)
		reply, want string
	}{
		"fixed text": {
			func(m *Message) { m.Fail(context.Background(), "Stikernya belum bisa dikirim, yaa.", cause) },
			"Stikernya belum bisa dikirim, yaa.", "Stikernya belum bisa dikirim, yaa (HTTP 503)",
		},
		"no cause": {
			func(m *Message) { m.Fail(context.Background(), "Media-nya dibutuhkan, yaa.", nil) },
			"Media-nya dibutuhkan, yaa.", "Media-nya dibutuhkan, yaa",
		},
		"only the first line is logged": {
			func(m *Message) { m.Fail(context.Background(), "Format: a\n\nContoh: b", nil) },
			"Format: a\n\nContoh: b", "Format: a",
		},
		"cause shown to the user": {
			func(m *Message) { m.FailDetail(context.Background(), "Gagal mengunduh", cause) },
			"Gagal mengunduh: " + cause.Error(), "Gagal mengunduh (HTTP 503)",
		},
		"text that is not fixed": {
			func(m *Message) { m.FailText(context.Background(), "Model tidak ada", "Model rahasia tidak ada", nil) },
			"Model rahasia tidak ada", "Model tidak ada",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var replies []string
			m := replyRecorder(&replies)
			if m.Failure() != "" {
				t.Fatal("a new message must not count as failed")
			}
			tc.run(m)
			if len(replies) != 1 || replies[0] != tc.reply {
				t.Errorf("replies = %q, want %q", replies, tc.reply)
			}
			if got := m.Failure(); got != tc.want {
				t.Errorf("Failure() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFirstFailureIsKept(t *testing.T) {
	m := &Message{}
	m.Failed("Unduhan gagal", nil)
	m.Failed("Balasan gagal dikirim", nil)
	if got := m.Failure(); got != "Unduhan gagal" {
		t.Fatalf("Failure() = %q", got)
	}
}

type decidedError bool

func (decidedError) Error() string       { return "decided" }
func (e decidedError) ServerFault() bool { return bool(e) }

func TestTellsServerFailuresApart(t *testing.T) {
	media := func(status int) error {
		return whatsmeow.DownloadHTTPError{Response: &http.Response{StatusCode: status}}
	}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"no cause":              {nil, false},
		"timeout":               {context.DeadlineExceeded, true},
		"no connection":         {&url.Error{Op: "Get", Err: &net.OpError{Op: "dial", Err: errors.New("refused")}}, true},
		"server by itself":      {decidedError(true), true},
		"user by itself":        {&url.Error{Op: "Get", Err: decidedError(false)}, false},
		"a page's own status":   {HTTPStatus(503), false},
		"WhatsApp offline":      {whatsmeow.ErrNotConnected, true},
		"WhatsApp silent":       {whatsmeow.ErrIQTimedOut, true},
		"no receipt":            {whatsmeow.ErrMessageTimedOut, true},
		"WhatsApp hangs up":     {&whatsmeow.DisconnectedError{Action: "message send"}, true},
		"WhatsApp broken":       {&whatsmeow.IQError{Code: 503}, true},
		"WhatsApp busy":         {&whatsmeow.IQError{Code: 429}, true},
		"WhatsApp refuses":      {&whatsmeow.IQError{Code: 401}, false},
		"media server broken":   {media(502), true},
		"media expired":         {media(410), false},
		"media without answer":  {whatsmeow.DownloadHTTPError{}, false},
		"other content":         {whatsmeow.ErrInvalidMediaSHA256, false},
		"a file for no program": {exec.Command("sh", "-c", "exit 3").Run(), false},
		"anything else":         {errors.New("404"), false},
	} {
		t.Run(name, func(t *testing.T) {
			m := &Message{}
			if tc.err != nil {
				tc.err = fmt.Errorf("unduh: %w", tc.err)
			}
			m.Failed("Gagal", tc.err)
			if got := m.ServerFailed(); got != tc.want {
				t.Errorf("ServerFailed() = %t for %v", got, tc.err)
			}
		})
	}
	// What follows from the first failure says nothing about its cause.
	m := &Message{}
	m.Failed("Link salah", nil)
	m.Failed("Balasan gagal dikirim", whatsmeow.ErrNotConnected)
	if m.ServerFailed() || (&Message{}).ServerFailed() {
		t.Error("a server is blamed for something else")
	}
}

func TestLongReasonIsShortened(t *testing.T) {
	m := &Message{}
	m.Failed(Reason(strings.Repeat("é", 500)), nil)
	if got := m.Failure(); len(got) > 160 || !strings.HasPrefix(got, "éé") {
		t.Fatalf("Failure() has %d bytes", len(got))
	}
}

func TestCauseNamesOnlyTheKindOfError(t *testing.T) {
	const secret = "https://cdn.example/x?q=isi+pesan"
	exitErr := exec.Command("sh", "-c", "exit 3").Run()
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"none":            {nil, ""},
		"timeout":         {fmt.Errorf("x %s: %w", secret, context.DeadlineExceeded), "waktu habis"},
		"net timeout":     {&url.Error{Op: "Get", URL: secret, Err: context.DeadlineExceeded}, "waktu habis"},
		"canceled":        {&url.Error{Op: "Get", URL: secret, Err: context.Canceled}, "dibatalkan"},
		"network":         {&url.Error{Op: "Get", URL: secret, Err: &net.OpError{Op: "dial", Err: errors.New(secret)}}, "jaringan"},
		"named by itself": {fmt.Errorf("%s: %w", secret, &statusError{detail: secret}), "HTTP 503"},
		"whatsapp media":  {fmt.Errorf("%s: %w", secret, whatsmeow.DownloadHTTPError{}), "HTTP 0"},
		"program":         {fmt.Errorf("%s: %w", secret, exitErr), "exit status 3"},
		"other content":   {fmt.Errorf("%s: %w", secret, whatsmeow.ErrInvalidMediaSHA256), "isi file tidak cocok"},
		"other file":      {fmt.Errorf("%s: %w", secret, whatsmeow.ErrInvalidMediaEncSHA256), "isi file tidak cocok"},
		"other key":       {fmt.Errorf("%s: %w", secret, whatsmeow.ErrInvalidMediaHMAC), "isi file tidak cocok"},
		"half a file":     {fmt.Errorf("%s: %w", secret, whatsmeow.ErrTooShortFile), "isi file tidak cocok"},
		"no answer":       {fmt.Errorf("%s: %w", secret, whatsmeow.ErrIQTimedOut), "waktu habis"},
		"no receipt":      {fmt.Errorf("%s: %w", secret, whatsmeow.ErrMessageTimedOut), "waktu habis"},
		"hung up":         {&whatsmeow.DisconnectedError{Action: secret}, "WhatsApp terputus"},
		"offline":         {fmt.Errorf("%s: %w", secret, whatsmeow.ErrNotConnected), "WhatsApp terputus"},
		"refused":         {fmt.Errorf("%s: %w", secret, &whatsmeow.IQError{Code: 503, Text: secret}), "WhatsApp 503"},
		"anything else":   {errors.New(secret), ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := causeOf(tc.err); got != tc.want {
				t.Errorf("causeOf() = %q, want %q", got, tc.want)
			}
		})
	}
}

type failingClient struct{}

func (failingClient) SendText(context.Context, types.JID, string, *waE2E.ContextInfo, ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
	return whatsmeow.SendResponse{}, errors.New("socket closed")
}

func TestUnsentReplyCountsAsFailure(t *testing.T) {
	parser := NewParser(failingClient{}, config.Config{})
	m := parser.Parse(context.Background(), textEvent(types.NewJID("628123456789", types.DefaultUserServer), types.EmptyJID))
	if _, err := m.Reply(context.Background(), "halo"); err == nil {
		t.Fatal("the send error was dropped")
	}
	if got := m.Failure(); got != "Balasan gagal dikirim" {
		t.Fatalf("Failure() = %q", got)
	}
}
