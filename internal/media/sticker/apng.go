package sticker

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"io"
	"math"
)

// apng writes an animated PNG in which every frame covers the whole canvas.
type apng struct {
	out      *bufio.Writer
	sequence int
	pixels   bytes.Buffer
	deflate  *zlib.Writer
}

func newAPNG(out io.Writer, size image.Point, frames int) *apng {
	a := &apng{out: bufio.NewWriter(out)}
	a.deflate, _ = zlib.NewWriterLevel(&a.pixels, zlib.BestSpeed)
	a.out.WriteString("\x89PNG\r\n\x1a\n")
	a.chunk("IHDR", append(uint32s(size.X, size.Y), 8, 6, 0, 0, 0)) // RGBA with 8 bits.
	a.chunk("acTL", uint32s(frames, 0))
	return a
}

// add appends a frame that stays for some milliseconds.
func (a *apng) add(img *image.RGBA, ms uint64) error {
	control := uint32s(a.next(), img.Rect.Dx(), img.Rect.Dy(), 0, 0)
	control = binary.BigEndian.AppendUint16(control, uint16(min(ms, math.MaxUint16)))
	control = binary.BigEndian.AppendUint16(control, 1000)
	a.chunk("fcTL", append(control, 0, 0))

	name := "IDAT"
	a.pixels.Reset()
	if a.sequence > 1 {
		name = "fdAT"
		a.pixels.Write(uint32s(a.next()))
	}
	a.deflate.Reset(&a.pixels)
	row := make([]byte, 1+4*img.Rect.Dx()) // It starts with the filter, none.
	for y := range img.Rect.Dy() {
		copy(row[1:], img.Pix[y*img.Stride:])
		for p := row[1:]; len(p) > 0; p = p[4:] {
			// The colors of a PNG are not multiplied with the alpha value.
			if alpha := uint32(p[3]); alpha > 0 && alpha < 255 {
				for i := range 3 {
					p[i] = uint8((uint32(p[i])*255 + alpha/2) / alpha)
				}
			}
		}
		if _, err := a.deflate.Write(row); err != nil {
			return err
		}
	}
	if err := a.deflate.Close(); err != nil {
		return err
	}
	return a.chunk(name, a.pixels.Bytes())
}

func (a *apng) close() error {
	a.chunk("IEND", nil)
	return a.out.Flush()
}

// next returns the number of the next chunk about a frame.
func (a *apng) next() int {
	a.sequence++
	return a.sequence - 1
}

// chunk returns the first error of all writes.
func (a *apng) chunk(name string, data []byte) error {
	head := append(uint32s(len(data)), name...)
	a.out.Write(head)
	a.out.Write(data)
	sum := crc32.Update(crc32.ChecksumIEEE(head[4:]), crc32.IEEETable, data)
	_, err := a.out.Write(binary.BigEndian.AppendUint32(nil, sum))
	return err
}

func uint32s(values ...int) []byte {
	var out []byte
	for _, v := range values {
		out = binary.BigEndian.AppendUint32(out, uint32(v))
	}
	return out
}
