package clients

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// fakeDownload streams size bytes the way whatsmeow does and counts what was
// accepted before the file refused more.
func fakeDownload(size int, accepted *int64) mediaDownloader {
	return func(_ context.Context, _ whatsmeow.DownloadableMessage, file whatsmeow.File) error {
		n, err := io.Copy(file, bytes.NewReader(make([]byte, size)))
		*accepted = n
		return err
	}
}

func TestDownloadStopsAtLimit(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	const limit = 1 << 20
	for name, tc := range map[string]struct {
		declared uint64
		actual   int
		wantErr  bool
	}{
		"fits":                       {limit, limit, false},
		"declared too large":         {limit + 1, 10, true},
		"actual larger than claimed": {10, 8 * limit, true},
		"size not declared":          {0, 8 * limit, true},
	} {
		t.Run(name, func(t *testing.T) {
			accepted := int64(-1)
			media := &waE2E.DocumentMessage{DirectPath: proto.String("/v/1.enc?oh=1"), FileLength: proto.Uint64(tc.declared)}
			data, err := downloadBounded(context.Background(), media, limit, fakeDownload(tc.actual, &accepted))
			var tooLarge *MediaTooLargeError
			if tc.wantErr {
				if !errors.As(err, &tooLarge) || tooLarge.Limit != limit || data != nil {
					t.Fatalf("len=%d err=%v", len(data), err)
				}
				if accepted > limit+mediaOverhead {
					t.Fatalf("%d bytes accepted past the limit", accepted)
				}
				if tc.declared > limit && accepted != -1 {
					t.Fatal("oversized media was requested")
				}
			} else if err != nil || len(data) != tc.actual {
				t.Fatalf("len=%d err=%v", len(data), err)
			}
			if left, _ := os.ReadDir(os.TempDir()); len(left) != 0 {
				t.Fatalf("temporary files left behind: %v", left)
			}
		})
	}
}

// whatsmeow moves on to its other media hosts after a failure, so an
// oversized file must also cancel the download.
func TestDownloadCancelsOnceOverLimit(t *testing.T) {
	media := &waE2E.ImageMessage{DirectPath: proto.String("/v/1.enc?oh=1")}
	_, err := downloadBounded(context.Background(), media, 100, func(ctx context.Context, _ whatsmeow.DownloadableMessage, file whatsmeow.File) error {
		_, err := file.Write(make([]byte, 4096))
		if err == nil || ctx.Err() == nil {
			t.Errorf("write err=%v, ctx err=%v", err, ctx.Err())
		}
		return err
	})
	var tooLarge *MediaTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("err = %v", err)
	}
	failed := errors.New("network")
	_, err = downloadBounded(context.Background(), media, 100, func(context.Context, whatsmeow.DownloadableMessage, whatsmeow.File) error { return failed })
	if !errors.Is(err, failed) {
		t.Fatalf("other errors must pass through: %v", err)
	}
}

func TestImageHelpersRejectHugeCanvas(t *testing.T) {
	c, bomb := &Client{}, imgsafetest.PNGHeader(17000, 17000)
	if _, err := c.ConvertToJPEG(bomb); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("ConvertToJPEG: %v", err)
	}
	if _, err := c.MakeJPEGThumb(bomb, 256, 256); !errors.Is(err, imgsafe.ErrTooLarge) {
		t.Fatalf("MakeJPEGThumb: %v", err)
	}
}
