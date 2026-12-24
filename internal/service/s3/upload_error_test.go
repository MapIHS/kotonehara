package s3

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The upload address carries a signature that lets anyone write the object, so
// it must not reach an error that callers log or show.
func TestUploadErrorsHideSignedURL(t *testing.T) {
	for name, uploadURL := range map[string]string{
		"connection dropped": "/put?X-Amz-Signature=SECRETSIG",
		"unparsable URL":     "://x?X-Amz-Signature=SECRETSIG",
	} {
		t.Run(name, func(t *testing.T) {
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						_ = conn.Close()
					}
					return
				}
				target := uploadURL
				if strings.HasPrefix(target, "/") {
					target = srv.URL + target
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"key": "k", "upload_url": target, "method": "PUT"}})
			}))
			defer srv.Close()
			_, err := New(srv.URL, 5*time.Second).Upload("a.bin", []byte("x"))
			if err == nil {
				t.Fatal("upload succeeded")
			}
			if strings.Contains(err.Error(), "SECRETSIG") || strings.Contains(err.Error(), "X-Amz") {
				t.Fatalf("signed URL leaked: %v", err)
			}
		})
	}
}
