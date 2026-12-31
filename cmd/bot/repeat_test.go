package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRepeatsUntilTheBotStops(t *testing.T) {
	var output bytes.Buffer
	log.SetOutput(&output)
	defer log.SetOutput(os.Stderr)
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		started, done := time.Now(), make(chan struct{})
		var runs, limits []time.Duration
		go func() {
			defer close(done)
			repeat(ctx, time.Hour, 30*time.Second, "game", func(ctx context.Context) error {
				runs = append(runs, time.Since(started))
				deadline, _ := ctx.Deadline()
				limits = append(limits, time.Until(deadline))
				if len(runs) == 2 {
					return errors.New("database gone")
				}
				return nil
			})
		}()
		time.Sleep(2*time.Hour + time.Minute)
		stop()
		<-done
		if len(runs) != 3 || runs[0] != 0 || runs[1] != time.Hour || runs[2] != 2*time.Hour {
			t.Errorf("ran after %v", runs)
		}
		for _, limit := range limits {
			if limit != 30*time.Second {
				t.Errorf("a run may take %v", limit)
			}
		}
	})
	if got := output.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "game cleanup: database gone") {
		t.Errorf("logged %q", got)
	}
}

func TestStoppingTheBotIsNoCleanupFailure(t *testing.T) {
	var output bytes.Buffer
	log.SetOutput(&output)
	defer log.SetOutput(os.Stderr)
	ctx, stop := context.WithCancel(t.Context())
	repeat(ctx, time.Hour, time.Minute, "game", func(ctx context.Context) error {
		stop()
		return ctx.Err()
	})
	if output.Len() != 0 {
		t.Errorf("logged %q", output.String())
	}
}
