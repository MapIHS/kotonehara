// Package mediaproc bounds expensive local media processes across bot features.
package mediaproc

import (
	"context"
	"os/exec"
	"strconv"
	"time"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
)

// formats are those of pictures, videos and sounds. FFmpeg goes by the content
// of a file, and others, such as playlists, make it open more files.
const formats = "aac,ac3,aiff,amr,apng,asf,avi,caf,flac,flv,gif,image2,jpeg_pipe,matroska,mov,mp3,mpeg,mpegts,ogg,png_pipe,wav,webp_pipe"

// Two processes are sufficient for a small bot and avoid CPU spikes.
var slots = make(chan struct{}, 2)

type Cmd struct {
	*exec.Cmd
	ctx    context.Context
	cancel context.CancelFunc
}

func CommandContext(ctx context.Context, name string, args ...string) *Cmd {
	switch name {
	case "ffmpeg":
		args = limitInputs(args)
	case "ffprobe":
		args = append([]string{"-format_whitelist", formats}, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return &Cmd{Cmd: cmd, ctx: ctx, cancel: cancel}
}

// limitInputs makes FFmpeg refuse other formats, and frames over the image
// limit. A GIF of a few bytes can declare a canvas that takes hundreds of
// megabytes to decode.
func limitInputs(args []string) []string {
	limited := make([]string, 0, len(args)+8)
	for _, arg := range args {
		if arg == "-i" {
			limited = append(limited, "-max_pixels", strconv.Itoa(imgsafe.MaxPixels), "-format_whitelist", formats)
		}
		limited = append(limited, arg)
	}
	return limited
}

func Command(name string, args ...string) *Cmd {
	return CommandContext(context.Background(), name, args...)
}

func LookPath(name string) (string, error) { return exec.LookPath(name) }

func (c *Cmd) acquire() error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	select {
	case slots <- struct{}{}:
		if err := c.ctx.Err(); err != nil {
			<-slots
			return err
		}
		return nil
	case <-c.ctx.Done():
		return c.ctx.Err()
	}
}
func (c *Cmd) Run() error {
	defer c.cancel()
	if err := c.acquire(); err != nil {
		return err
	}
	defer func() { <-slots }()
	return c.Cmd.Run()
}
func (c *Cmd) Output() ([]byte, error) {
	defer c.cancel()
	if err := c.acquire(); err != nil {
		return nil, err
	}
	defer func() { <-slots }()
	return c.Cmd.Output()
}
func (c *Cmd) CombinedOutput() ([]byte, error) {
	defer c.cancel()
	if err := c.acquire(); err != nil {
		return nil, err
	}
	defer func() { <-slots }()
	return c.Cmd.CombinedOutput()
}
