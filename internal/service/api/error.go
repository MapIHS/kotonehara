package api

import (
	"encoding/json"
	"fmt"
	"strings"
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
		message = strings.Join(strings.Fields(string(body)), " ")
		if len(message) > 180 {
			message = message[:180]
		}
	}

	return &HTTPError{Service: service, Status: statusCode, Message: message}
}
