package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/MapIHS/kotonehara/internal/service/httpclient"
	"github.com/MapIHS/kotonehara/internal/textutil"
)

// HTTPError is a non-2xx answer from Hararest. Message is the API's own
// message, possibly empty; Error keeps the "<service> api http <status>: <message>" form.
type HTTPError struct {
	Service string
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s api http %d", e.Service, e.Status)
	}
	return fmt.Sprintf("%s api http %d: %s", e.Service, e.Status, e.Message)
}

// LogReason leaves out Message, which can repeat what the user asked for.
func (e *HTTPError) LogReason() string { return fmt.Sprintf("HTTP %d", e.Status) }

// ServerFault also blames the server for a refused key of the bot, and for a job
// that is gone because Hararest restarted.
func (e *HTTPError) ServerFault() bool {
	return httpclient.ServerFault(e.Status) || e.Status == http.StatusUnauthorized || e.Status == http.StatusGone
}

// jobError is a job that Hararest accepted but could not finish. Service names
// the kind of job.
type jobError struct{ HTTPError }

func (e *jobError) Error() string { return fmt.Sprintf("Job %s gagal: %s", e.Service, e.Message) }

func (e *jobError) LogReason() string {
	if e.Status == 0 {
		return "" // An older Hararest does not tell.
	}
	return e.HTTPError.LogReason()
}

func apiHTTPStatusError(service string, statusCode int, body []byte) error {
	var payload struct {
		Message string      `json:"message"`
		Error   interface{} `json:"error"`
	}

	message := ""
	if len(body) > 0 && json.Unmarshal(body, &payload) == nil {
		message = strings.TrimSpace(payload.Message)
		if message == "" && payload.Error != nil {
			message = strings.TrimSpace(fmt.Sprint(payload.Error))
		}
	}

	if message == "" {
		message = textutil.Truncate(strings.Join(strings.Fields(string(body)), " "), 180, "")
	}

	return &HTTPError{Service: service, Status: statusCode, Message: message}
}
