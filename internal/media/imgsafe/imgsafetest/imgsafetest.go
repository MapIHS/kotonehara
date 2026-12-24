// Package imgsafetest builds tiny files that declare very large images.
package imgsafetest

import (
	"encoding/binary"
	"hash/crc32"
)

// PNGHeader returns a PNG that ends after its header.
func PNGHeader(width, height uint32) []byte {
	ihdr := []byte("IHDR")
	ihdr = binary.BigEndian.AppendUint32(ihdr, width)
	ihdr = binary.BigEndian.AppendUint32(ihdr, height)
	ihdr = append(ihdr, 8, 6, 0, 0, 0) // 8-bit RGBA
	out := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d")
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

// GIF returns a complete two-frame GIF whose frames cover one pixel of the
// declared canvas.
func GIF(width, height uint16) []byte {
	out := []byte("GIF89a")
	out = binary.LittleEndian.AppendUint16(out, width)
	out = binary.LittleEndian.AppendUint16(out, height)
	out = append(out, 0x80, 0, 0, 0, 0, 0, 255, 255, 255)
	frame := []byte{0x21, 0xf9, 4, 4, 10, 0, 0, 0, 0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 2, 0x44, 1, 0}
	out = append(out, frame...)
	out = append(out, frame...)
	return append(out, 0x3b)
}

// AnimatedWebP returns the header of an animated WebP with the given canvas.
func AnimatedWebP(width, height uint32) []byte {
	w, h := width-1, height-1
	vp8x := []byte{1 << 1, 0, 0, 0, byte(w), byte(w >> 8), byte(w >> 16), byte(h), byte(h >> 8), byte(h >> 16)}
	body := []byte("WEBPVP8X\x0a\x00\x00\x00")
	body = append(body, vp8x...)
	body = append(body, "ANIM\x06\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	body = append(body, "ANMF\x00\x00\x00\x00"...)
	out := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body)))
	return append(out, body...)
}
