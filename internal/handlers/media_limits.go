package handlers

import (
	"context"
	"errors"
	"fmt"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
	"github.com/MapIHS/kotonehara/internal/media/sticker"
	"github.com/MapIHS/kotonehara/internal/message"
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
	case errors.Is(err, sticker.ErrAnimationTooLarge):
		return "Animasinya terlalu panjang atau resolusinya terlalu besar, yaa."
	}
	return fallback
}

// failMedia fails the command because its media could not be used.
func failMedia(ctx context.Context, m *message.Message, err error, fallback message.Reason) {
	m.FailText(ctx, fallback, mediaErrorText(err, string(fallback)), err)
}
