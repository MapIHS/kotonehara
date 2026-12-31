package main

import (
	"context"
	"log"
	"time"
)

// repeat runs clean at once and then regularly until ctx ends. Each run may
// take as long as limit; a failed one is tried again at the next turn.
func repeat(ctx context.Context, every, limit time.Duration, name string, clean func(context.Context) error) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, limit)
		err := clean(runCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("%s cleanup: %v", name, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
