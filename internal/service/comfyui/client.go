// Package comfyui calls the text-to-image API (ComfyUI on Modal).
package comfyui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/service/httpclient"
)

const (
	maxImageBytes = 16 << 20
	maxRedirects  = 10
)

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

// Client sends the Modal proxy token to the origin of its base URL only.
type Client struct {
	endpoint string
	http     *http.Client
}

// StatusError is an answer other than an image.
type StatusError struct{ Status int }

func (e *StatusError) Error() string { return fmt.Sprintf("comfyui http %d", e.Status) }

// requestError names the kind of failure without the address, which would
// otherwise end up in the logs; the cause stays available to errors.Is.
type requestError struct {
	kind  string
	cause error
}

func (e *requestError) Error() string { return "comfyui request failed: " + e.kind }
func (e *requestError) Unwrap() error { return e.cause }

func newRequestError(err error) error {
	var dns *net.DNSError
	var network net.Error
	kind := "connection"
	switch {
	case errors.Is(err, context.Canceled):
		kind = "canceled"
	case errors.As(err, &network) && network.Timeout():
		kind = "timeout"
	case errors.As(err, &dns):
		kind = "dns"
	}
	return &requestError{kind: kind, cause: err}
}

// New returns a client whose timeout covers one whole Generate call.
func New(baseURL, tokenID, tokenSecret string, timeout time.Duration) *Client {
	base := httpclient.WithHeaders(httpclient.New(baseURL, timeout), baseURL, map[string]string{
		"Modal-Key": tokenID, "Modal-Secret": tokenSecret,
	})
	// After 150 seconds Modal answers 303 to a result URL on the same host,
	// which blocks until the image is ready and may redirect again.
	base.HTTP.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		first := via[0].URL
		if len(via) > maxRedirects || req.URL.Scheme != first.Scheme || !strings.EqualFold(req.URL.Host, first.Host) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &Client{endpoint: base.BaseURL, http: base.HTTP}
}

// Generate returns a PNG. It is not retried: a repeated request would pay for
// a second image.
func (c *Client) Generate(ctx context.Context, prompt string, width, height int) ([]byte, error) {
	payload, err := json.Marshal(map[string]any{"prompt": prompt, "width": width, "height": height})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, newRequestError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, newRequestError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Status: resp.StatusCode}
	}
	image, err := io.ReadAll(io.LimitReader(resp.Body, maxImageBytes+1))
	if err != nil {
		return nil, newRequestError(err)
	}
	if len(image) > maxImageBytes {
		return nil, errors.New("comfyui: image exceeds the size limit")
	}
	if !bytes.HasPrefix(image, pngMagic) {
		return nil, errors.New("comfyui: answer is not a PNG")
	}
	return image, nil
}
