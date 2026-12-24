package handlers

import (
	"errors"
	"fmt"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
)

// mediaErrorText tells the user when media was refused for its size, and
// returns fallback for any other failure.
func mediaErrorText(err error, fallback string) string {
	var tooLarge *clients.MediaTooLargeError
	switch {
	case errors.As(err, &tooLarge):
		return fmt.Sprintf("Filenya terlalu besar, yaa. Maksimal %d MB.", tooLarge.Limit>>20)
	case errors.Is(err, imgsafe.ErrTooLarge):
		return fmt.Sprintf("Resolusi gambarnya terlalu besar, yaa. Maksimal %d megapiksel.", imgsafe.MaxPixels/1_000_000)
	}
	return fallback
}
