// Package serve runs an HTTP server that finishes its requests when
// systemd stops it.
package serve

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)

// Grace is how long in-flight requests get to finish after SIGTERM. A
// reboot action stops the agent while its start request is still
// answering; log streams never finish and are cut when it runs out.
var Grace = 3 * time.Second

// Serve serves h on ln until SIGTERM or SIGINT, then lets requests in
// flight finish (up to Grace) before returning nil.
func Serve(ln net.Listener, h http.Handler) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return serve(ctx, ln, h)
}

func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), Grace)
	defer cancel()
	if err := srv.Shutdown(sctx); errors.Is(err, context.DeadlineExceeded) {
		srv.Close()
	}
	return nil
}
