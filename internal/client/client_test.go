package client_test

import (
	"context"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
)

// Compile-time assertion that internal/client.Client satisfies appcore.EngineClient.
var _ appcore.EngineClient = (*client.Client)(nil)

func TestReconnectBackoffBoundedAndCancellable(t *testing.T) {
	c := client.New(client.Options{IPCAddress: "nonexistent"})
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := c.ReconnectBackoff(ctx); err == nil {
		t.Fatalf("expected context cancellation during backoff")
	}
}
