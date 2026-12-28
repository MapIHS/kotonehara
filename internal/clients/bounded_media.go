package clients

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"go.mau.fi/whatsmeow"
)

const (
	// MaxMediaBytes bounds media a command loads into memory.
	MaxMediaBytes = 64 << 20
	// mediaOverhead is the padding and checksum WhatsApp adds when encrypting.
	mediaOverhead = 32
)

// MediaTooLargeError reports media over the limit of the command using it.
type MediaTooLargeError struct{ Limit int64 }

func (e *MediaTooLargeError) Error() string {
	return fmt.Sprintf("media melebihi batas %d MB", e.Limit>>20)
}

func (e *MediaTooLargeError) LogReason() string { return "file terlalu besar" }

type mediaDownloader func(context.Context, whatsmeow.DownloadableMessage, whatsmeow.File) error

// Download fetches WhatsApp media of at most limit bytes.
func (c *Client) Download(ctx context.Context, media whatsmeow.DownloadableMessage, limit int64) ([]byte, error) {
	if c == nil || c.WA == nil || media == nil {
		return nil, errors.New("media tidak tersedia")
	}
	return downloadBounded(ctx, media, limit, c.WA.DownloadToFile)
}

// downloadBounded goes through a temporary file because whatsmeow reads whole
// responses into memory, and the declared size comes from the sender, who can
// claim anything.
func downloadBounded(ctx context.Context, media whatsmeow.DownloadableMessage, limit int64, download mediaDownloader) ([]byte, error) {
	if sized, ok := media.(interface{ GetFileLength() uint64 }); ok && sized.GetFileLength() > uint64(limit) {
		return nil, &MediaTooLargeError{limit}
	}
	media, err := withDirectPath(media)
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp("", "kotonehara-media-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = file.Close()
		_ = os.Remove(file.Name())
	}()

	// Canceling stops whatsmeow from trying its other hosts.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	bounded := &boundedFile{File: file, max: limit + mediaOverhead, onExceed: cancel}
	err = download(ctx, media, bounded)
	if bounded.exceeded {
		return nil, &MediaTooLargeError{limit}
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > limit {
		return nil, &MediaTooLargeError{limit}
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(io.NewSectionReader(file, 0, info.Size()), data); err != nil {
		return nil, err
	}
	return data, nil
}

// boundedFile refuses to grow past max.
type boundedFile struct {
	*os.File
	max      int64
	exceeded bool
	onExceed func()
}

func (f *boundedFile) allow(offset, size int64) error {
	if offset >= 0 && size >= 0 && offset <= f.max && size <= f.max-offset {
		return nil
	}
	f.exceeded = true
	f.onExceed()
	return errors.New("media melebihi batas")
}

func (f *boundedFile) Write(p []byte) (int, error) {
	offset, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if err := f.allow(offset, int64(len(p))); err != nil {
		return 0, err
	}
	return f.File.Write(p)
}

func (f *boundedFile) WriteAt(p []byte, offset int64) (int, error) {
	if err := f.allow(offset, int64(len(p))); err != nil {
		return 0, err
	}
	return f.File.WriteAt(p, offset)
}

func (f *boundedFile) Truncate(size int64) error {
	if err := f.allow(0, size); err != nil {
		return err
	}
	return f.File.Truncate(size)
}

// ReadFrom keeps io.Copy from bypassing Write through *os.File.
func (f *boundedFile) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{f}, r)
}
