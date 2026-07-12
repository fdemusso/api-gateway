package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"
)

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

func waitForListening(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			conn.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server never started listening on %s", addr)
}

func TestRun_InFlightRequestCompletesAcrossShutdown(t *testing.T) {
	addr := freeAddr(t)
	started := make(chan struct{})
	release := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	})

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- Run(ctx, addr, handler, 2*time.Second) }()

	waitForListening(t, addr)

	respErr := make(chan error, 1)
	go func() {
		resp, err := http.Get(fmt.Sprintf("http://%s/", addr))
		if err == nil {
			resp.Body.Close()
		}
		respErr <- err
	}()

	<-started
	cancel() // trigger shutdown while request is in flight
	time.Sleep(50 * time.Millisecond)
	close(release) // let the in-flight handler finish

	if err := <-respErr; err != nil {
		t.Errorf("in-flight request failed across shutdown: %v", err)
	}
	if err := <-runErr; err != nil {
		t.Errorf("Run returned error: %v", err)
	}
}

func TestRun_RejectsNewConnectionsAfterShutdown(t *testing.T) {
	addr := freeAddr(t)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- Run(ctx, addr, handler, 2*time.Second) }()

	waitForListening(t, addr)
	cancel()

	if err := <-runErr; err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if _, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		t.Error("expected connection to be refused after shutdown, got none")
	}
}
