package handlers

import (
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

const execMarker = "__TEST_PWD__="

func TestOwnerExecTimeoutKillsBackgroundChildren(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _ = runOwnerExecCommand(ctx, dir, "sleep 6 & echo $! > child; sleep 6", execMarker)
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("returned after %s", took)
	}
	raw, err := os.ReadFile(dir + "/child")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	// A killed child may stay a zombie until init reaps it.
	for range 100 {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil || strings.Contains(string(stat), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatal("background child still running after the timeout")
}

func TestOwnerExecDoesNotWaitForBackgroundChild(t *testing.T) {
	start := time.Now()
	out, err := runOwnerExecCommand(context.Background(), t.TempDir(), "sleep 6 & echo selesai", execMarker)
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("returned after %s", took)
	}
	if text, _ := splitOwnerExecPWD(out, execMarker); err != nil || text != "selesai" {
		t.Fatalf("text=%q err=%v", text, err)
	}
}

func TestOwnerExecBoundsOutputAndKeepsDirectory(t *testing.T) {
	dir := t.TempDir()
	out, err := runOwnerExecCommand(context.Background(), dir, "echo AWAL; head -c 20000000 /dev/zero | tr '\\0' x; exit 3", execMarker)
	if len(out) > 1<<20 {
		t.Fatalf("%d bytes of output kept", len(out))
	}
	text, pwd := splitOwnerExecPWD(out, execMarker)
	if pwd != dir || !strings.HasPrefix(text, "AWAL\n") {
		t.Fatalf("pwd=%q text=%.20q", pwd, text)
	}
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("err = %v", err)
	}
}

func TestOwnerExecShortOutputIsComplete(t *testing.T) {
	out, err := runOwnerExecCommand(context.Background(), t.TempDir(), "seq 1 12000; echo error >&2", execMarker)
	text, _ := splitOwnerExecPWD(out, execMarker)
	if err != nil || !strings.HasPrefix(text, "1\n2\n3\n") || !strings.HasSuffix(text, "11999\n12000\nerror") || strings.Count(text, "\n") != 12000 {
		t.Fatalf("%d bytes, err=%v", len(text), err)
	}
}

func TestOwnerExecReplyIsValidUTF8(t *testing.T) {
	for offset := range 4 {
		got := ownerExecReply(strings.Repeat("x", offset)+strings.Repeat("😀", ownerExecMaxReplySize/4), "/app", "T")
		if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) || len(got) > ownerExecMaxReplySize || !strings.HasSuffix(got, "wd: /app") {
			t.Errorf("offset %d: broken reply", offset)
		}
	}
	if got := ownerExecReply("biner \xff\xfe", "/app", "T"); !utf8.ValidString(got) {
		t.Errorf("binary output gave invalid text")
	}
}
