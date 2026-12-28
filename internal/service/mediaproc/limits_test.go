package mediaproc

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MapIHS/kotonehara/internal/media/imgsafe/imgsafetest"
)

func TestInputsOfFFmpegAreLimited(t *testing.T) {
	limits := []string{"-max_pixels", "20000000", "-format_whitelist", formats}
	for _, tt := range []struct{ args, want []string }{
		{
			[]string{"ffmpeg", "-y", "-i", "a.gif", "-t", "2", "-i", "b.png", "out.mp4"},
			slices.Concat([]string{"ffmpeg", "-y"}, limits, []string{"-i", "a.gif", "-t", "2"}, limits, []string{"-i", "b.png", "out.mp4"}),
		},
		{[]string{"ffprobe", "-v", "error", "a.mp4"}, []string{"ffprobe", "-format_whitelist", formats, "-v", "error", "a.mp4"}},
		{[]string{"webpmux", "-i", "x"}, []string{"webpmux", "-i", "x"}},
	} {
		cmd := CommandContext(context.Background(), tt.args[0], tt.args[1:]...)
		cmd.cancel()
		if !slices.Equal(cmd.Args, tt.want) {
			t.Errorf("args = %q, want %q", cmd.Args, tt.want)
		}
	}
}

func TestFFmpegRefusesHugeCanvas(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	convert := func(name string, data []byte) error {
		in := filepath.Join(dir, name)
		if err := os.WriteFile(in, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return Command("ffmpeg", "-v", "error", "-y", "-i", in, "-frames:v", "1", "-vf", "scale=64:64", in+".png").Run()
	}
	if err := convert("small.gif", imgsafetest.GIF(320, 240)); err != nil {
		t.Fatalf("normal GIF refused: %v", err)
	}
	// 6000x6000 is over the limit but still harmless if the limit is missing.
	if err := convert("huge.gif", imgsafetest.GIF(6000, 6000)); err == nil {
		t.Fatal("ffmpeg decoded a canvas over the limit")
	}
}

// FFmpeg goes by the content of a file. A playlist would make it open other
// files of the server.
func TestFFmpegDoesNotFollowPlaylists(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	secret := filepath.Join(dir, "secret.ts")
	generate(t, secret, "-c:v", "mpeg4", "-c:a", "aac")
	for name, playlist := range map[string]string{
		"hls":    "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\n" + secret + "\n#EXT-X-ENDLIST\n",
		"concat": "ffconcat version 1.0\nfile secret.ts\n",
	} {
		in := filepath.Join(dir, "input")
		if err := os.WriteFile(in, []byte(playlist), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := Command("ffmpeg", "-v", "error", "-y", "-i", in, "-c", "copy", filepath.Join(dir, "out.mp4")).CombinedOutput(); err == nil {
			t.Errorf("%s: ffmpeg copied the other file: %s", name, out)
		}
		if out, err := Command("ffprobe", "-v", "error", "-show_entries", "format=duration", in).CombinedOutput(); err == nil {
			t.Errorf("%s: ffprobe read the other file: %s", name, out)
		}
	}
}

func TestFFmpegReadsWhatPeopleSend(t *testing.T) {
	needFFmpeg(t)
	video, audio, picture := []string{"-an"}, []string{"-vn"}, []string{"-an", "-frames:v", "1"}
	// Few builds of FFmpeg can write AMR. This is a second of silence.
	amr := append([]byte("#!AMR\n"), bytes.Repeat(append([]byte{0x3c}, make([]byte, 31)...), 50)...)
	for name, args := range map[string][]string{
		"a.mp4": {"-c:v", "mpeg4", "-c:a", "aac"}, "a.mov": {"-c:v", "mpeg4", "-c:a", "aac"}, "a.3gp": {"-c:v", "mpeg4", "-c:a", "aac"},
		"a.mkv": {"-c:v", "mpeg4", "-c:a", "aac"}, "a.webm": {"-c:v", "libvpx", "-c:a", "libopus"}, "a.avi": {"-c:v", "mpeg4", "-c:a", "mp3"},
		"a.flv": {"-c:v", "flv", "-c:a", "aac"}, "a.wmv": {"-c:v", "wmv2", "-c:a", "wmav2"}, "a.ts": {"-c:v", "mpeg4", "-c:a", "aac"},
		"a.mpg": {"-c:v", "mpeg2video", "-r", "25", "-c:a", "mp2"},
		"a.gif": video, "a.apng": video, "a.png": picture, "a.jpg": picture, "a.webp": picture,
		"a.m4a": audio, "a.mp3": audio, "a.ogg": {"-vn", "-c:a", "libopus"}, "a.wav": audio, "a.aac": audio, "a.flac": audio,
		"a.wma": {"-vn", "-c:a", "wmav2"}, "a.aiff": audio, "a.caf": audio, "a.ac3": audio,
		"a.amr": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), name)
			if args != nil {
				generate(t, path, args...)
			} else if err := os.WriteFile(path, amr, 0o600); err != nil {
				t.Fatal(err)
			}
			// Nothing but the content may tell the format.
			in := filepath.Join(filepath.Dir(path), "input")
			if err := os.Rename(path, in); err != nil {
				t.Fatal(err)
			}
			if out, err := Command("ffmpeg", "-v", "error", "-i", in, "-f", "null", "-").CombinedOutput(); err != nil {
				t.Errorf("%v: %s", err, out)
			}
		})
	}
}

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg tidak tersedia")
	}
}

// generate writes a second of a test picture and a tone to path.
func generate(t *testing.T, path string, args ...string) {
	t.Helper()
	all := slices.Concat(strings.Fields("-v error -y -f lavfi -i testsrc=d=1:s=64x64:r=10 -f lavfi -i sine=d=1:r=48000"), args, []string{path})
	if out, err := exec.Command("ffmpeg", all...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v: %s", filepath.Base(path), err, out)
	}
}
