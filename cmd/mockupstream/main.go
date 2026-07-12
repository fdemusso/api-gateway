// Command mockupstream is a dev-only controllable upstream: it echoes the
// received X-Request-Id and supports a ?delay= knob to exercise the
// gateway's 504 path.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"
)

func main() {
	addr := flag.String("addr", ":9000", "address to listen on")
	flag.Parse()

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if d := r.URL.Query().Get("delay"); d != "" {
			delay, err := time.ParseDuration(d)
			if err != nil {
				http.Error(w, fmt.Sprintf("invalid delay: %v", err), http.StatusBadRequest)
				return
			}
			time.Sleep(delay)
		}

		reqID := r.Header.Get("X-Request-Id")
		w.Header().Set("X-Request-Id", reqID)
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "mockupstream received request_id=%s\n", reqID)
	})

	log.Printf("mockupstream listening on %s", *addr)
	if err := http.ListenAndServe(*addr, nil); err != nil {
		log.Fatal(err)
	}
}
