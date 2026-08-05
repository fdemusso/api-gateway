package httpserver

import (
	"net/http"
	"sync/atomic"
)

// HandlerSnapshot holds an atomic pointer to an http.Handler, allowing
// thread-safe hot-swapping of the underlying HTTP routing/middleware tree.
type HandlerSnapshot struct {
	ptr atomic.Pointer[http.Handler]
}

// NewHandlerSnapshot initializes a HandlerSnapshot with an initial http.Handler.
func NewHandlerSnapshot(initial http.Handler) *HandlerSnapshot {
	s := &HandlerSnapshot{}
	s.Swap(initial)
	return s
}

// Swap atomically replaces the current http.Handler with a new one.
func (s *HandlerSnapshot) Swap(h http.Handler) {
	s.ptr.Store(&h)
}

// ServeHTTP delegates request handling to the current atomic http.Handler snapshot.
func (s *HandlerSnapshot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := *s.ptr.Load()
	h.ServeHTTP(w, r)
}
