package rpc

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestCancelRequest(t *testing.T) {
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	defer c2sR.Close()
	defer c2sW.Close()
	defer s2cR.Close()
	defer s2cW.Close()

	started := make(chan struct{})
	cancelled := make(chan struct{})

	server := NewPeer(s2cW, func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "slow" {
			close(started)
			<-ctx.Done()
			close(cancelled)
			return nil, ctx.Err()
		}
		return "ok", nil
	})
	client := NewPeer(c2sW, nil)

	go server.Serve(c2sR)
	go client.Serve(s2cR)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.Call(ctx, "slow", nil, nil)
	}()

	<-started
	cancel()

	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("server handler context was not cancelled")
	}
	if err := <-errCh; err == nil {
		t.Fatal("expected cancellation error from Call")
	}
}
