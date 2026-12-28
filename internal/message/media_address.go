package message

import (
	"strings"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var (
	mediaKinds = []protoreflect.Name{"imageMessage", "videoMessage", "stickerMessage", "audioMessage", "documentMessage"}

	// addressFields say where a file is, how to decrypt it and how commands
	// have to treat it. All kinds of media use the same names.
	addressFields = []protoreflect.Name{
		"URL", "directPath", "mediaKey", "fileSHA256", "fileEncSHA256", "fileLength",
		"mimetype", "isAnimated", "isLottie", "gifPlayback",
	}
)

// SentMediaCache knows the media that the bot sent: SentMedia returns the
// MediaAddress of a message, or nil.
type SentMediaCache interface {
	SentMedia(id string) *waE2E.Message
}

// MediaAddress returns only what is needed to download the media in msg: no
// text, no thumbnail and no quoted message. Without media it returns nil.
func MediaAddress(msg *waE2E.Message) *waE2E.Message {
	content, address := UnwrapMessage(msg).ProtoReflect(), &waE2E.Message{}
	for _, name := range mediaKinds {
		kind := content.Descriptor().Fields().ByName(name)
		if !content.Has(kind) {
			continue
		}
		media, kept := content.Get(kind).Message(), address.ProtoReflect().Mutable(kind).Message()
		for _, field := range fieldsOf(media) {
			kept.Set(field, media.Get(field))
		}
		return address
	}
	return nil
}

// fieldsOf returns the address fields that media has a value for.
func fieldsOf(media protoreflect.Message) []protoreflect.FieldDescriptor {
	var fields []protoreflect.FieldDescriptor
	for _, name := range addressFields {
		if field := media.Descriptor().Fields().ByName(name); field != nil && media.Has(field) {
			fields = append(fields, field)
		}
	}
	return fields
}

// correctQuote returns quoted with the address of the message that was really
// sent, and the names of the fields that were missing or different.
func correctQuote(quoted, sent *waE2E.Message) (*waE2E.Message, string) {
	var wrong []string
	for _, name := range mediaKinds {
		kind := sent.ProtoReflect().Descriptor().Fields().ByName(name)
		media, quotedMedia := sent.ProtoReflect().Get(kind).Message(), quoted.ProtoReflect().Get(kind).Message()
		for _, field := range fieldsOf(media) {
			if !quotedMedia.Get(field).Equal(media.Get(field)) {
				wrong = append(wrong, string(field.Name()))
			}
		}
	}
	if len(wrong) == 0 {
		return quoted, ""
	}
	corrected := &waE2E.Message{}
	proto.Merge(corrected, quoted)
	proto.Merge(corrected, sent)
	return corrected, strings.Join(wrong, " ")
}
