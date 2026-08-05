package httpserver_test

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/flaviodemusso/api-gateway/internal/platform/httpserver"
)

func TestHandlerSnapshot_ServeHTTPAndSwap(t *testing.T) {
	h1 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("v1"))
	})
	h2 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("v2"))
	})

	snapshot := httpserver.NewHandlerSnapshot(h1)

	// Test initial handler
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/", nil)
	snapshot.ServeHTTP(rec1, req1)
	if rec1.Body.String() != "v1" {
		t.Fatalf("got body %q, want %q", rec1.Body.String(), "v1")
	}

	// Swap handler
	snapshot.Swap(h2)

	// Test swapped handler
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	snapshot.ServeHTTP(rec2, req2)
	if rec2.Body.String() != "v2" {
		t.Fatalf("got body %q, want %q", rec2.Body.String(), "v2")
	}
}

func TestHandlerSnapshot_ConcurrentSwapAndServe(t *testing.T) {
	h1 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("v1"))
	})
	h2 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("v2"))
	})

	snapshot := httpserver.NewHandlerSnapshot(h1)

	var wg sync.WaitGroup
	const numGoroutines = 50

	// Launch concurrent readers
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				snapshot.ServeHTTP(rec, req)
				body := rec.Body.String()
				if body != "v1" && body != "v2" {
					t.Errorf("unexpected body during concurrent serve: %q", body)
				}
			}
		}()
	}

	// Launch concurrent swappers
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				snapshot.Swap(h1)
			} else {
				snapshot.Swap(h2)
			}
		}(i)
	}

	wg.Wait()
}
