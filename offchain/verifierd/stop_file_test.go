package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStopFileCancelsAndPreservesState(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "pending.json")
	if err := os.WriteFile(state, []byte("pending nonce"), 0600); err != nil {
		t.Fatal(err)
	}
	stop := filepath.Join(dir, "stop")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go watchStopFile(ctx, stop, cancel)
	select {
	case <-ctx.Done():
		t.Fatal("stopped before request")
	case <-time.After(30 * time.Millisecond):
	}
	if err := os.WriteFile(stop, nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("stop timed out")
	}
	if data, err := os.ReadFile(state); err != nil || string(data) != "pending nonce" {
		t.Fatalf("state changed: %q %v", data, err)
	}
}
