package clients

import (
	"net/url"
	"strings"

	"go.mau.fi/whatsmeow"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// ErrMediaAddress reports media that does not say where its file is.
var ErrMediaAddress error = mediaAddressError{}

type mediaAddressError struct{}

func (mediaAddressError) Error() string { return "media tanpa alamat file" }

func (mediaAddressError) LogReason() string { return "tanpa alamat file" }

// withDirectPath returns media with the path that whatsmeow downloads from,
// which some messages only have in their URL. The host of the URL is not used:
// whatsmeow asks the hosts that WhatsApp gave it.
func withDirectPath(media whatsmeow.DownloadableMessage) (whatsmeow.DownloadableMessage, error) {
	if strings.HasPrefix(media.GetDirectPath(), "/") {
		return media, nil
	}
	source, ok := media.(interface {
		proto.Message
		GetURL() string
	})
	if !ok {
		return nil, ErrMediaAddress
	}
	link, err := url.Parse(source.GetURL())
	if err != nil || len(link.Path) < 2 || link.RawQuery == "" {
		return nil, ErrMediaAddress
	}
	complete := proto.Clone(source).ProtoReflect()
	complete.Set(complete.Descriptor().Fields().ByName("directPath"), protoreflect.ValueOfString(link.RequestURI()))
	return complete.Interface().(whatsmeow.DownloadableMessage), nil
}
