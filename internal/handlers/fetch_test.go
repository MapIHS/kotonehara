package handlers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
	"github.com/MapIHS/kotonehara/internal/message"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
)

func fetchResponse(contentType string, body io.Reader) *http.Response {
	header := http.Header{}
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	return &http.Response{StatusCode: 200, ContentLength: -1, Header: header, Body: io.NopCloser(body)}
}

type countingReader struct {
	r    io.Reader
	read int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	return n, err
}

type endless struct{ pattern string }

func (e endless) Read(p []byte) (int, error) {
	return copy(p, strings.Repeat(e.pattern, len(p)/len(e.pattern)+1)), nil
}

func TestFetchReadsOnlyTheTextItCanShow(t *testing.T) {
	for name, contentType := range map[string]string{
		"declared text": "text/plain", "declared JSON": "application/json", "detected text": "",
	} {
		t.Run(name, func(t *testing.T) {
			source := &countingReader{r: endless{"[],\n"}}
			ct, body, err := readFetchBody(fetchResponse(contentType, source))
			if err != nil || !isTextLike(ct) {
				t.Fatalf("ct=%q err=%v", ct, err)
			}
			if source.read > 1<<20 {
				t.Fatalf("read %d bytes of text", source.read)
			}
			if got := textFetchReply(body); len(got) > maxTextReplySize || !strings.HasSuffix(got, "...") {
				t.Fatalf("reply is %d bytes and does not show it was cut", len(got))
			}
		})
	}
}

func TestFetchStillReadsWholeFiles(t *testing.T) {
	want := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 3<<20)...)
	ct, body, err := readFetchBody(fetchResponse("", bytes.NewReader(want)))
	if err != nil || ct != "image/png" || !bytes.Equal(body, want) {
		t.Fatalf("ct=%q len=%d err=%v", ct, len(body), err)
	}
}

func TestFetchPrettyPrintStaysSmall(t *testing.T) {
	// Indenting adds two spaces per level, so 19 KB of brackets became 190 MB.
	nested := []byte(strings.Repeat("[", 9999) + strings.Repeat("]", 9999))
	wide := []byte("[" + strings.Repeat("[],", 80_000) + "[]]")
	quoted := []byte(`{"a":"\"` + strings.Repeat("[", 5000) + `"}`)
	for name, body := range map[string][]byte{"nested": nested, "wide": wide} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		got := textFetchReply(body)
		runtime.ReadMemStats(&after)
		if used := after.TotalAlloc - before.TotalAlloc; used > 32<<20 {
			t.Errorf("%s: %d MB allocated for a %d KB body", name, used>>20, len(body)>>10)
		}
		if len(got) > maxTextReplySize || got == "" {
			t.Errorf("%s: reply is %d bytes", name, len(got))
		}
	}
	if got := textFetchReply(quoted); !strings.HasPrefix(got, "{\n  \"a\"") {
		t.Errorf("brackets inside text counted as nesting: %.20q", got)
	}
	if got := textFetchReply([]byte(`{"b":[1,2],"a":"x"}`)); got != "{\n  \"a\": \"x\",\n  \"b\": [\n    1,\n    2\n  ]\n}" {
		t.Errorf("normal JSON changed: %q", got)
	}
}

func TestFetchTextIsValidUTF8(t *testing.T) {
	for offset := range 4 {
		got := textFetchReply([]byte(strings.Repeat("x", offset) + strings.Repeat("😀", maxTextReplySize/4)))
		if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) || len(got) > maxTextReplySize {
			t.Errorf("offset %d: broken cut", offset)
		}
	}
	if got := textFetchReply([]byte("caf\xe9")); !utf8.ValidString(got) {
		t.Errorf("Latin-1 page gave invalid text %q", got)
	}
	for offset := range 4 {
		name := sanitizeFilename(strings.Repeat("x", offset) + strings.Repeat("あ", 60))
		if !utf8.ValidString(name) || strings.ContainsRune(name, utf8.RuneError) || len(name) > 120 {
			t.Errorf("offset %d: broken filename %q", offset, name)
		}
	}
	if name := sanitizeFilename("caf\xe9.txt"); !utf8.ValidString(name) {
		t.Errorf("invalid filename %q", name)
	}
}

// A picture nobody's phone can open safely is sent as a file, which WhatsApp
// does not decode on arrival.
func TestFetchSendsHugeImageAsDocument(t *testing.T) {
	for name, tc := range map[string]struct {
		body []byte
		want string
	}{
		"normal": {imgsafetest.PNGHeader(800, 600), "Gambar belum bisa dikirim"},
		"huge":   {imgsafetest.PNGHeader(17000, 17000), "Berkas belum bisa dikirim"},
	} {
		t.Run(name, func(t *testing.T) {
			m := &message.Message{}
			replies := recordReplies(m)
			// Not connected, so the upload fails and the reply shows which kind was tried.
			client := clients.New(whatsmeow.NewClient(&store.Device{}, nil), config.Config{}, nil)
			u, _ := url.Parse("https://example.com/a.png")
			sendFetchedMedia(context.Background(), client, m, u, "image/png", tc.body)
			if len(*replies) != 1 || !strings.Contains((*replies)[0], tc.want) {
				t.Fatalf("replies = %q", *replies)
			}
		})
	}
}

// fetchFrom runs .fetch on url with every connection made by dial.
func fetchFrom(t *testing.T, url string, dial func(context.Context, string, string) (net.Conn, error)) (*message.Message, []string) {
	t.Helper()
	var replies []string
	m := handlerMessage(url, &replies)
	transport := &http.Transport{DialContext: dial, DisableKeepAlives: true}
	fetchCmd(context.Background(), &clients.Client{HTTP: &http.Client{Transport: transport}}, m, config.Config{})
	return m, replies
}

// fetchServer returns a dial function that reaches a local server running
// handler, whatever address is asked for: .fetch refuses local addresses.
func fetchServer(t *testing.T, handler http.HandlerFunc) func(context.Context, string, string) (net.Conn, error) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
}

// Connecting to a dead site takes seconds, so trying twice doubles the wait.
func TestFetchGivesUpAfterOneFailedConnection(t *testing.T) {
	dials := 0
	m, replies := fetchFrom(t, "https://203.0.113.1/a.png", func(context.Context, string, string) (net.Conn, error) {
		dials++
		return nil, &net.OpError{Op: "dial", Err: errors.New("host unreachable")}
	})
	if dials != 1 {
		t.Errorf("connected %d times, want 1", dials)
	}
	if want := "Gagal mengambil konten, yaa."; len(replies) != 1 || replies[0] != want {
		t.Errorf("replies = %q, want %q", replies, want)
	}
	if got, want := m.Failure(), "Gagal mengambil konten, yaa (jaringan)"; got != want {
		t.Errorf("Failure() = %q, want %q", got, want)
	}
}

func TestFetchSendsOneRequest(t *testing.T) {
	methods := make(chan string, 4)
	m, replies := fetchFrom(t, "http://203.0.113.1/data", fetchServer(t, func(w http.ResponseWriter, r *http.Request) {
		methods <- r.Method
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"a":1}`)
	}))
	if n, first := len(methods), <-methods; n != 1 || first != http.MethodGet {
		t.Errorf("%d requests, the first a %s; want one GET", n, first)
	}
	if want := "{\n  \"a\": 1\n}"; len(replies) != 1 || replies[0] != want {
		t.Errorf("replies = %q, want %q", replies, want)
	}
	if got := m.Failure(); got != "" {
		t.Errorf("Failure() = %q, want none", got)
	}
}

func TestFetchRefusesLargeContentWithoutDownloadingIt(t *testing.T) {
	var sent atomic.Int64
	done := make(chan struct{}, 2)
	_, replies := fetchFrom(t, "http://203.0.113.1/big.bin", fetchServer(t, func(w http.ResponseWriter, r *http.Request) {
		defer func() { done <- struct{}{} }()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(maxFetchBytes+1, 10))
		chunk := make([]byte, 1<<20)
		for r.Method == http.MethodGet && sent.Load() < maxFetchBytes {
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the server is still sending")
	}
	if want := "Ukuran konten terlalu besar, yaa."; len(replies) != 1 || replies[0] != want {
		t.Errorf("replies = %q, want %q", replies, want)
	}
	// What the system buffers before the connection closes does not count.
	if got := sent.Load(); got > maxFetchBytes/4 {
		t.Errorf("the server sent %d MB of a file that is refused", got>>20)
	}
}
