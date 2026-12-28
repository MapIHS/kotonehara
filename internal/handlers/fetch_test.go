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
	"github.com/MapIHS/kotonehara/internal/service/httpclient"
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
	if got := textFetchReply([]byte(`{"b":[1,2],"a":"x"}`)); got != "{\n  \"b\": [\n    1,\n    2\n  ],\n  \"a\": \"x\"\n}" {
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
	return fetchAs(t, false, url, 0, dial)
}

// fetchAs is fetchFrom for a given sender. timeout is the time limit of the
// client that all commands share; 0 means none.
func fetchAs(t *testing.T, owner bool, url string, timeout time.Duration, dial func(context.Context, string, string) (net.Conn, error)) (*message.Message, []string) {
	t.Helper()
	var replies []string
	m := handlerMessage(url, &replies)
	m.IsOwner = owner
	transport := &http.Transport{DialContext: dial, DisableKeepAlives: true, ResponseHeaderTimeout: timeout}
	shared := httpclient.Public(&http.Client{Transport: transport, Timeout: timeout}, net.DefaultResolver)
	fetchCmd(context.Background(), &clients.Client{HTTP: shared}, m, config.Config{})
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

const (
	testHararest    = "http://203.0.113.1"
	testHararestKey = "0123456789abcdef0123456789abcdef"
)

func setHararest(t *testing.T) {
	t.Helper()
	t.Setenv("BASEAPI_URL", testHararest+"/")
	t.Setenv("HARAREST_API_KEY", testHararestKey)
}

// Anyone who gets the key sent for them can use the whole API for free.
func TestFetchSendsTheHararestKeyOnlyForTheOwner(t *testing.T) {
	setHararest(t)
	for name, tc := range map[string]struct {
		owner bool
		url   string
		want  bool
	}{
		"owner":                      {true, testHararest + "/api/brave/search?q=a", true},
		"someone else":               {false, testHararest + "/api/brave/search?q=a", false},
		"owner on another site":      {true, "http://203.0.113.2/api/brave/search?q=a", false},
		"owner on another port":      {true, testHararest + ":8080/api/brave/search?q=a", false},
		"owner sent to the API":      {true, "http://203.0.113.2/to-api", false},
		"owner sent away by the API": {true, testHararest + "/to-other-site", false},
	} {
		t.Run(name, func(t *testing.T) {
			last := make(chan bool, 4)
			_, replies := fetchAs(t, tc.owner, tc.url, 0, fetchServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/to-api":
					http.Redirect(w, r, testHararest+"/api/x", http.StatusFound)
					return
				case "/to-other-site":
					http.Redirect(w, r, "http://203.0.113.2/x", http.StatusFound)
					return
				}
				last <- r.Header.Get("X-API-Key") == testHararestKey
				w.Header().Set("Content-Type", "text/plain")
				_, _ = io.WriteString(w, "ok")
			}))
			if len(replies) != 1 || replies[0] != "ok" {
				t.Fatalf("replies = %q, want ok", replies)
			}
			if got := <-last; got != tc.want {
				t.Errorf("key sent = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestFetchShowsTheHararestErrorToTheOwner(t *testing.T) {
	setHararest(t)
	const short = "Gagal mengambil konten (HTTP 400), yaa."
	for name, tc := range map[string]struct {
		owner             bool
		url, ctype, reply string
	}{
		"owner":                 {true, testHararest + "/api/x", "application/json", short + "\n\n{\n  \"message\": \"q wajib diisi\"\n}"},
		"owner, not text":       {true, testHararest + "/api/x", "application/octet-stream", short},
		"someone else":          {false, testHararest + "/api/x", "application/json", short},
		"owner on another site": {true, "http://203.0.113.2/x", "application/json", short},
	} {
		t.Run(name, func(t *testing.T) {
			m, replies := fetchAs(t, tc.owner, tc.url, 0, fetchServer(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.ctype)
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"message":"q wajib diisi"}`)
			}))
			if len(replies) != 1 || replies[0] != tc.reply {
				t.Errorf("replies = %q, want %q", replies, tc.reply)
			}
			if got, want := m.Failure(), "Gagal mengambil konten (HTTP 400)"; got != want {
				t.Errorf("Failure() = %q, want %q", got, want)
			}
		})
	}
}

// Some endpoints take longer than the shared client waits. Giving up early
// would report a working endpoint as broken.
func TestFetchWaitsForSlowHararestEndpoints(t *testing.T) {
	setHararest(t)
	const timeout = 100 * time.Millisecond
	_, replies := fetchAs(t, true, testHararest+"/api/x", timeout, fetchServer(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(3 * timeout)
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "ok")
	}))
	if len(replies) != 1 || replies[0] != "ok" {
		t.Errorf("replies = %q, want ok", replies)
	}
}

func TestFetchKeepsHararestRedirectsOffLocalAddresses(t *testing.T) {
	setHararest(t)
	var requests atomic.Int64
	_, replies := fetchAs(t, true, testHararest+"/api/x", 0, fetchServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "http://127.0.0.1/admin", http.StatusFound)
	}))
	if want := "Gagal mengambil konten, yaa."; len(replies) != 1 || replies[0] != want {
		t.Errorf("replies = %q, want %q", replies, want)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("%d requests, want 1", got)
	}
}

// Links and long IDs must survive, or the answer of an API cannot be checked.
func TestFetchShowsJSONUnchanged(t *testing.T) {
	const body = `{"url":"https://a.test/?x=1&y=<2>","id":7318517012345678901,"a":[1.50,"é"]}` + "\n"
	const want = "{\n  \"url\": \"https://a.test/?x=1&y=<2>\",\n  \"id\": 7318517012345678901,\n  \"a\": [\n    1.50,\n    \"é\"\n  ]\n}"
	if got := textFetchReply([]byte(body)); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	const broken = `{"a":1`
	if got := textFetchReply([]byte(broken)); got != broken {
		t.Errorf("broken JSON became %q", got)
	}
}

func TestFetchAcceptsSpacesInTheSearch(t *testing.T) {
	got := make(chan string, 1)
	_, replies := fetchFrom(t, "http://203.0.113.1/api/search?q=kucing lucu&lang=id", fetchServer(t, func(w http.ResponseWriter, r *http.Request) {
		got <- r.URL.Query().Get("q")
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "ok")
	}))
	if len(replies) != 1 || replies[0] != "ok" {
		t.Fatalf("replies = %q, want ok", replies)
	}
	if q := <-got; q != "kucing lucu" {
		t.Errorf("q = %q", q)
	}
}
