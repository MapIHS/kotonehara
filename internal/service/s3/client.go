package s3

import (
	"os"
	"time"

	"github.com/MapIHS/kotonehara/internal/service/httpclient"
)

type Client struct {
	*httpclient.Client
}

// New returns a client for the go-tempupload service at baseURL. It sends
// BASES3_API_KEY there, never to the storage that receives the file.
func New(baseURL string, timeout time.Duration) *Client {
	return &Client{
		Client: httpclient.WithAPIKey(httpclient.New(baseURL, timeout), baseURL, os.Getenv("BASES3_API_KEY")),
	}
}
