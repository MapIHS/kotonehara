package clients

import (
	"net"
	"net/http"
	"time"

	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/service/httpclient"
	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
)

type Client struct {
	WA    *whatsmeow.Client
	Calls *meowcaller.Client

	admins   *adminCache
	albums   *albumCache
	viewOnce *viewOnceCache

	audioStickers *audioStickerCache
	sentMedia     sentMediaCache
	cfg           config.Config

	// HTTP opens links of users and other services, so it only reaches the
	// public internet.
	HTTP *http.Client
}

func New(c *whatsmeow.Client, cfg config.Config, callClient *meowcaller.Client) *Client {
	return &Client{
		WA:            c,
		Calls:         callClient,
		cfg:           cfg,
		admins:        newAdminCache(cfg.AdminTTL),
		albums:        newAlbumCache(),
		viewOnce:      newViewOnceCache(),
		audioStickers: newAudioStickerCache(),
		HTTP:          httpclient.Public(httpclient.New("", 20*time.Second).HTTP, net.DefaultResolver),
	}
}
