package server

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Con un stream SSE abierto, apagar tiene que terminar enseguida y sin error.
func TestShutdownWithOpenStream(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	s, err := New(Config{DataDir: t.TempDir(), Listen: []string{addr}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, []core.Module{fakeMod{"demo"}}) }()

	var resp *http.Response
	for i := 0; i < 50; i++ {
		if resp, err = http.Get("http://" + addr + "/api/stream?topics=demo."); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	go bufio.NewReader(resp.Body).ReadString(0) // queda leyendo el stream

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run terminó con error: %v", err)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("tardó %s en apagar", d)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("Run no terminó")
	}
}
