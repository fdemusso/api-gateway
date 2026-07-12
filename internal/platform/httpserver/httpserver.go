// Package httpserver bootstraps the net/http server and its graceful
// shutdown/drain lifecycle. It carries no gateway-domain knowledge.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Run starts an http.Server on addr with handler and blocks until ctx is
// cancelled, then calls Shutdown with a drainTimeout deadline.
func Run(ctx context.Context, addr string, handler http.Handler, drainTimeout time.Duration) error {
	srv := &http.Server{Addr: addr, Handler: handler}

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("httpserver: shutdown: %w", err)
	}
	return nil
}
