package httpclient

import "net/http"

// ServerFault says whether an answer with this status means that the server
// broke, was too slow, or had too much to do.
func ServerFault(status int) bool {
	return status >= 500 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests
}
