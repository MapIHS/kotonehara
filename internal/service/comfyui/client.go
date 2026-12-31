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
	"regexp"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/service/httpclient"
)

const (
	maxImageBytes = 16 << 20
	maxListBytes  = 64 << 10
	maxRedirects  = 10
)

var (
	pngMagic = []byte("\x89PNG\r\n\x1a\n")
	// Model names become command options, so they start with a letter: a
	// number picks from the list.
	modelName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,19}$`)

	ErrNoModelList = errors.New("comfyui: no model list address")
)

// StyleTags marks a model that expects English tags instead of sentences.
const StyleTags = "tag"

// Model is one entry of the API's catalog.
type Model struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	PromptStyle string `json:"prompt_style"`
}

// Request describes one image. An empty Model means the API's default.
type Request struct {
	Model  string `json:"model,omitempty"`
	Prompt string `json:"prompt"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Client sends the Modal proxy token to the origins of its two addresses only.
type Client struct {
	endpoint string
	models   string
	http     *http.Client
}

// StatusError is an answer other than an image.
type StatusError struct{ Status int }

func (e *StatusError) Error() string { return fmt.Sprintf("comfyui http %d", e.Status) }

func (e *StatusError) LogReason() string { return fmt.Sprintf("HTTP %d", e.Status) }

// ServerFault is false only for a refused prompt: the rest is up to Modal.
func (e *StatusError) ServerFault() bool { return e.Status != http.StatusBadRequest }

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

// New returns a client whose timeout covers one whole Generate call. Modal
// serves the model list on a host of its own; modelsURL may be empty.
func New(baseURL, modelsURL, tokenID, tokenSecret string, timeout time.Duration) *Client {
	token := map[string]string{"Modal-Key": tokenID, "Modal-Secret": tokenSecret}
	base := httpclient.WithHeaders(httpclient.New(baseURL, timeout), baseURL, token)
	httpclient.WithHeaders(base, modelsURL, token)
	// After 150 seconds Modal answers 303 to a result URL on the same host,
	// which blocks until the image is ready and may redirect again.
	base.HTTP.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		first := via[0].URL
		if len(via) > maxRedirects || req.URL.Scheme != first.Scheme || !strings.EqualFold(req.URL.Host, first.Host) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &Client{endpoint: base.BaseURL, models: strings.TrimRight(modelsURL, "/"), http: base.HTTP}
}

// Generate returns a PNG. It is not retried: a repeated request would pay for
// a second image.
func (c *Client) Generate(ctx context.Context, image Request) ([]byte, error) {
	payload, err := json.Marshal(image)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, newRequestError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	data, err := c.read(req, maxImageBytes)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(data, pngMagic) {
		return nil, errors.New("comfyui: answer is not a PNG")
	}
	return data, nil
}

// Models returns the catalog; the first entry is the API's default model.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	if c.models == "" {
		return nil, ErrNoModelList
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.models, nil)
	if err != nil {
		return nil, newRequestError(err)
	}
	data, err := c.read(req, maxListBytes)
	if err != nil {
		return nil, err
	}
	var list struct{ Models []Model }
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, errors.New("comfyui: unreadable model list")
	}
	if len(list.Models) == 0 {
		return nil, errors.New("comfyui: empty model list")
	}
	seen := map[string]bool{}
	for _, model := range list.Models {
		if !modelName.MatchString(model.Name) || seen[model.Name] {
			return nil, errors.New("comfyui: unusable model name in the list")
		}
		seen[model.Name] = true
	}
	return list.Models, nil
}

func (c *Client) read(req *http.Request, limit int64) ([]byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, newRequestError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Status: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, newRequestError(err)
	}
	if int64(len(data)) > limit {
		return nil, errors.New("comfyui: answer exceeds the size limit")
	}
	return data, nil
}
