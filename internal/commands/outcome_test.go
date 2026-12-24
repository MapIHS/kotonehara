package commands

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// captureLog returns what run prints, without colors and spinner frames.
func captureLog(t *testing.T, run func()) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stdout
	os.Stdout = file
	defer func() { os.Stdout = previous; _ = file.Close() }()
	run()
	out, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	text := regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`).ReplaceAllString(string(out), "")
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		lines = append(lines, line[strings.LastIndex(line, "\r")+1:])
	}
	return strings.Join(lines, "\n")
}

func outcomeMessage(body string) *message.Message {
	_, query, _ := strings.Cut(body, " ")
	return &message.Message{
		Body: body, Query: query, PushName: "Hara", Sender: types.NewJID("628123", types.DefaultUserServer),
		Reply: func(context.Context, string, ...whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
			return whatsmeow.SendResponse{}, nil
		},
	}
}

func TestLogTellsSuccessFromFailure(t *testing.T) {
	isolateCommands(t)
	type run = func(context.Context, *clients.Client, *message.Message, config.Config)
	Register(&Command{Name: "ok", IsPrefix: true, Exec: run(func(ctx context.Context, _ *clients.Client, m *message.Message, _ config.Config) {
		_, _ = m.Reply(ctx, "beres")
	})})
	Register(&Command{Name: "bad", IsPrefix: true, Exec: run(func(ctx context.Context, _ *clients.Client, m *message.Message, _ config.Config) {
		m.Fail(ctx, "Media belum bisa diambil, yaa.", context.DeadlineExceeded)
	})})
	Register(&Command{Name: "boom", IsPrefix: true, Exec: run(func(context.Context, *clients.Client, *message.Message, config.Config) {
		panic("rusak")
	})})
	Register(&Command{Name: "media", IsPrefix: true, IsMedia: true, Exec: nil})
	Register(&Command{Name: "query", IsPrefix: true, IsQuery: true, Exec: nil})
	Register(&Command{Name: "group", IsPrefix: true, IsGroup: true, Exec: nil})
	Register(&Command{Name: "private", IsPrefix: true, IsPrivate: true, Exec: nil})
	Register(&Command{Name: "nsfw", IsPrefix: true, IsPrivate: true, Tags: "nsfw", Exec: nil})
	Register(&Command{Name: "paid", IsPrefix: true, Exec: nil})

	for name, tc := range map[string]struct {
		body  string
		group bool
		quota func(context.Context, string, []string) (bool, string, error)
		want  string
	}{
		"success":       {body: ".ok isi rahasia", want: "[✓] Hara use command ok\n"},
		"failure":       {body: ".bad isi rahasia", want: "[✗] Hara use command bad: Media belum bisa diambil, yaa (waktu habis)\n"},
		"panic":         {body: ".boom isi rahasia", want: "[✗] Hara use command boom: Perintah berhenti karena panic\n"},
		"needs media":   {body: ".media isi rahasia", want: "[✗] Hara use command media: Media-nya dibutuhkan, yaa\n"},
		"needs query":   {body: ".query", want: "[✗] Hara use command query: Kueri-nya dibutuhkan, yaa\n"},
		"group only":    {body: ".group isi rahasia", want: "[✗] Hara use command group: Hanya untuk grup, yaa\n"},
		"private only":  {body: ".private isi rahasia", group: true, want: "[✗] Hara use command private: Hanya untuk chat pribadi, yaa\n"},
		"out of quota":  {body: ".paid isi rahasia", quota: func(context.Context, string, []string) (bool, string, error) { return false, "Kuota Hara habis", nil }, want: "[✗] Hara use command paid: Kuota harian habis\n"},
		"not a command": {body: "halo isi rahasia", want: ""},
		"unknown":       {body: ".entah isi rahasia", want: ""},
		"wrong prefix":  {body: "ok isi rahasia", want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			quotaCheck = tc.quota
			m := outcomeMessage(tc.body)
			m.IsGroup = tc.group
			got := captureLog(t, func() {
				defer func() { _ = recover() }()
				CommandExec(context.Background(), nil, m, config.Config{Prefix: "."})
			})
			if got != tc.want {
				t.Errorf("log = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLogNamesACommandCutOffByShutdown(t *testing.T) {
	isolateCommands(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	Register(&Command{Name: "slow", IsPrefix: true, Exec: func(context.Context, *clients.Client, *message.Message, config.Config) {
		cancel()
		time.Sleep(50 * time.Millisecond)
	}})
	got := captureLog(t, func() { CommandExec(ctx, nil, outcomeMessage(".slow"), config.Config{Prefix: "."}) })
	if want := "[✗] Hara use command slow: Bot berhenti sebelum perintah selesai\n"; got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestCooldownIsLoggedOncePerWarning(t *testing.T) {
	isolateCommands(t)
	SetCooldown(time.Hour)
	Register(&Command{Name: "ok", IsPrefix: true, Exec: func(context.Context, *clients.Client, *message.Message, config.Config) {}})
	cfg := config.Config{Prefix: "."}
	previous := sendCooldownSticker
	sendCooldownSticker = func(context.Context, *clients.Client, *message.Message) {}
	t.Cleanup(func() { sendCooldownSticker = previous })
	got := captureLog(t, func() {
		for range 4 {
			CommandExec(context.Background(), nil, outcomeMessage(".ok"), cfg)
		}
	})
	want := "[✓] Hara use command ok\n[✗] Hara use command ok: Perintah diulang terlalu cepat\n"
	if got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestNameCannotForgeLogLines(t *testing.T) {
	isolateCommands(t)
	Register(&Command{Name: "ok", IsPrefix: true, Exec: func(context.Context, *clients.Client, *message.Message, config.Config) {}})
	m := outcomeMessage(".ok")
	m.PushName = "Hara\n[✗] Lain use command ok\r\x1b[2K"
	got := captureLog(t, func() { CommandExec(context.Background(), nil, m, config.Config{Prefix: "."}) })
	if strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "[✓] Hara") {
		t.Fatalf("log = %q", got)
	}
}

func TestLateCommandIsLogged(t *testing.T) {
	isolateCommands(t)
	Register(&Command{Name: "tourl", As: []string{"url"}, IsPrefix: true, Exec: nil})
	cfg := config.Config{Prefix: "."}
	got := captureLog(t, func() {
		LogLate(".url isi rahasia", "Hara", 12*time.Minute+40*time.Second, cfg)
		LogLate("halo isi rahasia", "Hara", time.Hour, cfg)
	})
	if want := "[✗] Hara use command tourl: Pesan terlambat 12 menit\n"; got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}
