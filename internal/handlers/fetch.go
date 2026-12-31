package handlers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/message"
	"github.com/MapIHS/kotonehara/internal/service/httpclient"
	"github.com/MapIHS/kotonehara/internal/textutil"
)

const (
	maxFetchBytes    int64 = 100 * 1024 * 1024
	maxTextReplySize       = 65536
	// Longer JSON would be cut in the reply anyway. Indenting adds two spaces
	// per level, so deep nesting can turn kilobytes into hundreds of megabytes.
	maxPrettyJSONBytes = 256 << 10
	maxPrettyJSONDepth = 32
	fetchTimeout       = 45 * time.Second
)

// hararestFetchClient returns a copy of shared that sends the bot's Hararest
// key. Slow endpoints may use all of fetchTimeout: the shorter limit of the
// shared client would report them as broken.
func hararestFetchClient(shared *http.Client) *http.Client {
	client := *shared
	client.Timeout = 0
	if transport, ok := client.Transport.(*http.Transport); ok {
		transport = transport.Clone()
		transport.ResponseHeaderTimeout = 0
		client.Transport = transport
	}
	return httpclient.WithHararestKey(&httpclient.Client{HTTP: &client}).HTTP
}

func newFetchRequest(ctx context.Context, u *url.URL) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; kotonehara/1.0; +https://github.com/MapIHS/kotonehara)")
	req.Header.Set("Accept", "*/*")
	return req, nil
}

func isTextLike(ct string) bool {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType = ct
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))

	return strings.HasPrefix(mediaType, "text/") ||
		strings.Contains(mediaType, "json") ||
		strings.Contains(mediaType, "xml") ||
		mediaType == "application/javascript" ||
		mediaType == "application/x-www-form-urlencoded"
}

func mediaTypeFromContentType(ct string) string {
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(ct))
	}
	return strings.ToLower(strings.TrimSpace(mediaType))
}

func filenameFromURL(u *url.URL, ct string) string {
	base := path.Base(u.Path)
	if base == "." || base == "/" || base == "" {
		base = "file"
	}
	base = sanitizeFilename(base)

	mediaType := mediaTypeFromContentType(ct)
	if !strings.Contains(path.Base(base), ".") {
		if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
			base += exts[0]
		}
	}
	return base
}

func sanitizeFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			return '_'
		case r < 32:
			return -1
		default:
			return r
		}
	}, strings.TrimSpace(name))

	if name == "" {
		return "file"
	}
	return textutil.Truncate(name, 120, "")
}

func parseFetchURL(raw string) (*url.URL, error) {
	u, err := url.ParseRequestURI(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("scheme tidak didukung")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("host kosong")
	}
	// People type spaces in a search. Go escapes them in the path only.
	u.RawQuery = strings.ReplaceAll(u.RawQuery, " ", "%20")
	return u, nil
}

func fetchCmd(ctx context.Context, client *clients.Client, m *message.Message, cfg config.Config) {
	_ = cfg

	u, err := parseFetchURL(m.Query)
	if err != nil {
		m.Fail(ctx, "Awali URL dengan http:// atau https://, yaa.", nil)
		return
	}

	fetchCtx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()

	if err := httpclient.CheckPublic(fetchCtx, u, net.DefaultResolver); err != nil {
		m.Fail(ctx, "Tujuan URL tidak diizinkan atau tidak dapat diverifikasi, yaa.", err)
		return
	}
	httpClient := client.HTTP
	// The owner can test the Hararest API. With the key anyone else could use
	// all of it for free, past the bot's quota and chat rules.
	apiTest := m.IsOwner && httpclient.IsHararest(u)
	if apiTest {
		httpClient = hararestFetchClient(httpClient)
	}

	req, err := newFetchRequest(fetchCtx, u)
	if err != nil {
		m.Fail(ctx, "URL tidak valid, yaa.", err)
		return
	}

	resp, err := httpClient.Do(req)
	if err != nil || resp == nil {
		m.Fail(ctx, "Gagal mengambil konten, yaa.", err)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		text := fmt.Sprintf("Gagal mengambil konten (HTTP %d), yaa.", resp.StatusCode)
		if apiTest && isTextLike(resp.Header.Get("Content-Type")) {
			if _, body, err := readFetchBody(resp); err == nil && len(body) > 0 {
				text += "\n\n" + textFetchReply(body)
			}
		}
		m.FailText(ctx, "Gagal mengambil konten", text, message.HTTPStatus(resp.StatusCode))
		return
	}
	// The body has not been read yet, so refusing here downloads nothing.
	if tooLarge(resp.Header.Get("Content-Length")) {
		m.Fail(ctx, "Ukuran konten terlalu besar, yaa.", nil)
		return
	}

	ct, body, err := readFetchBody(resp)
	if err != nil || len(body) == 0 {
		m.Fail(ctx, "Konten kosong atau gagal dibaca, yaa.", err)
		return
	}
	if int64(len(body)) > maxFetchBytes {
		m.Fail(ctx, "Ukuran konten terlalu besar, yaa.", nil)
		return
	}

	if !isTextLike(ct) {
		sendFetchedMedia(ctx, client, m, u, ct, body)
		return
	}

	m.Reply(ctx, textFetchReply(body))
}

// readFetchBody returns the content type and body of resp. Of a text it reads
// only what a reply can use; other content may end one byte over maxFetchBytes.
func readFetchBody(resp *http.Response) (string, []byte, error) {
	reader := bufio.NewReader(resp.Body)
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		head, _ := reader.Peek(512)
		ct = http.DetectContentType(head)
	}
	limit := maxFetchBytes
	if isTextLike(ct) {
		limit = maxPrettyJSONBytes
	}
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	return ct, body, err
}

func tooLarge(contentLength string) bool {
	if contentLength == "" {
		return false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(contentLength), 10, 64)
	return err == nil && n > maxFetchBytes
}

func sendFetchedMedia(ctx context.Context, client *clients.Client, m *message.Message, u *url.URL, ct string, body []byte) {
	mediaType := mediaTypeFromContentType(ct)

	switch {
	case strings.HasPrefix(mediaType, "image/") && imgsafe.Check(body) == nil:
		if _, err := client.SendImage(ctx, m.From, body, "", m.ID); err != nil {
			m.Fail(ctx, "Gambar belum bisa dikirim, yaa.", err)
		}
	case strings.HasPrefix(mediaType, "video/"):
		if _, err := client.SendVideo(ctx, m.From, body, false, "", m.ID); err != nil {
			m.Fail(ctx, "Video belum bisa dikirim, yaa.", err)
		}
	case strings.HasPrefix(mediaType, "audio/"):
		if _, err := client.SendAudio(ctx, m.From, body, false, m.ID); err != nil {
			name := filenameFromURL(u, ct)
			if _, docErr := client.SendDocument(ctx, m.From, body, name, "", m.ID); docErr != nil {
				m.Fail(ctx, "Audio belum bisa dikirim, yaa.", docErr)
			}
		}
	default:
		name := filenameFromURL(u, ct)
		if _, err := client.SendDocument(ctx, m.From, body, name, "", m.ID); err != nil {
			m.Fail(ctx, "Berkas belum bisa dikirim, yaa.", err)
		}
	}
}

func textFetchReply(body []byte) string {
	txt := string(body)

	if len(body) <= maxPrettyJSONBytes && jsonDepth(body) <= maxPrettyJSONDepth {
		// Decoding first would round long IDs and escape the & in links.
		var pretty bytes.Buffer
		if json.Indent(&pretty, bytes.TrimSpace(body), "", "  ") == nil {
			txt = pretty.String()
		}
	}
	return textutil.Truncate(txt, maxTextReplySize, "\n\n...")
}

// jsonDepth returns the deepest nesting of brackets outside strings.
func jsonDepth(data []byte) int {
	depth, deepest := 0, 0
	inString := false
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case inString && c == '\\':
			i++
		case c == '"':
			inString = !inString
		case inString:
		case c == '[' || c == '{':
			depth++
			deepest = max(deepest, depth)
		case c == ']' || c == '}':
			depth--
		}
	}
	return deepest
}

func init() {
	commands.Register(&commands.Command{
		Name:        "fetch",
		As:          []string{"fetch", "f"},
		Tags:        "tools",
		Description: "Ambil konten dari URL http/https",
		IsQuery:     true,
		IsPrefix:    true,
		NoRefund:    true,
		Exec:        fetchCmd,
	})
}
