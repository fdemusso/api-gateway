package proxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

func TestBufferPool_Get(t *testing.T) {
	bp := &bufferPool{
		pool: &sync.Pool{
			New: func() any {
				return make([]byte, bufferSize)
			},
		},
	}

	buf := bp.Get()
	if len(buf) != bufferSize {
		t.Fatalf("expected len %d, got %d", bufferSize, len(buf))
	}
	if cap(buf) < bufferSize {
		t.Fatalf("expected cap >= %d, got %d", bufferSize, cap(buf))
	}
}

func TestBufferPool_PutAndReuse(t *testing.T) {
	bp := &bufferPool{
		pool: &sync.Pool{
			New: func() any {
				return make([]byte, bufferSize)
			},
		},
	}

	buf := bp.Get()
	buf[0] = 0xAA

	bp.Put(buf)

	reused := bp.Get()
	if len(reused) != bufferSize {
		t.Fatalf("expected len %d, got %d", bufferSize, len(reused))
	}
	if reused[0] != 0xAA && reused[0] != 0 {
		t.Fatalf("expected reused buffer content to persist or fresh buffer from pool")
	}
}

func TestBufferPool_DiscardSmallBufferOnPut(t *testing.T) {
	bp := &bufferPool{
		pool: &sync.Pool{
			New: func() any {
				return make([]byte, bufferSize)
			},
		},
	}

	smallBuf := make([]byte, 1024)
	bp.Put(smallBuf)

	got := bp.Get()
	if len(got) != bufferSize {
		t.Fatalf("expected len %d, got %d", bufferSize, len(got))
	}
	if cap(got) < bufferSize {
		t.Fatalf("expected cap >= %d, got %d", bufferSize, cap(got))
	}
}

func TestBufferPool_DiscardSmallBufferOnGet(t *testing.T) {
	p := &sync.Pool{}
	p.Put(make([]byte, 512))

	bp := &bufferPool{pool: p}

	got := bp.Get()
	if len(got) != bufferSize {
		t.Fatalf("expected len %d, got %d", bufferSize, len(got))
	}
	if cap(got) < bufferSize {
		t.Fatalf("expected cap >= %d, got %d", bufferSize, cap(got))
	}
}

func TestBufferPool_RuntimeStreaming(t *testing.T) {
	payload := make([]byte, 5*1024*1024)
	for i := range payload {
		payload[i] = byte(i % 256)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer upstream.Close()

	target, _ := url.Parse(upstream.URL)
	handler := New(target, Config{
		MaxRequestBodyBytes: 10 * 1024 * 1024,
		UpstreamTimeout:     5 * time.Second,
	})

	proxyServer := httptest.NewServer(handler)
	defer proxyServer.Close()

	var wg sync.WaitGroup
	concurrentReqs := 20
	errCh := make(chan error, concurrentReqs)

	for i := 0; i < concurrentReqs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := http.Get(proxyServer.URL)
			if err != nil {
				errCh <- err
				return
			}
			defer res.Body.Close()
			b, err := io.ReadAll(res.Body)
			if err != nil {
				errCh <- err
				return
			}
			if !bytes.Equal(b, payload) {
				t.Errorf("payload mismatch in concurrent request: got len %d, want len %d", len(b), len(payload))
			}
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent error: %v", err)
	}
}

func BenchmarkBufferPool(b *testing.B) {
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			buf := sharedBufferPool.Get()
			sharedBufferPool.Put(buf)
		}
	})
}
