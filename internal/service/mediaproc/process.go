// Package mediaproc bounds expensive local media processes across bot features.
package mediaproc

import (
	"context"
	"os/exec"
	"strconv"
	"time"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe"
)

// Two processes are sufficient for a small bot and avoid CPU spikes.
var slots = make(chan struct{}, 2)

type Cmd struct {
	*exec.Cmd
	ctx    context.Context
	cancel context.CancelFunc
}

func CommandContext(ctx context.Context, name string, args ...string) *Cmd {
	if name == "ffmpeg" {
		args = limitInputPixels(args)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return &Cmd{Cmd: cmd, ctx: ctx, cancel: cancel}
}

// limitInputPixels makes FFmpeg refuse frames over the image limit. A GIF of a
// few bytes can declare a canvas that takes hundreds of megabytes to decode.
func limitInputPixels(args []string) []string {
	limited := make([]string, 0, len(args)+4)
	for _, arg := range args {
		if arg == "-i" {
			limited = append(limited, "-max_pixels", strconv.Itoa(imgsafe.MaxPixels))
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
