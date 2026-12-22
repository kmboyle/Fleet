package serve

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// A request in flight when the stop comes still gets its answer, and a
// request that never ends (a log stream) is cut after Grace.
func TestServeFinishesInFlight(t *testing.T) {
	defer func(g time.Duration) { Grace = g }(Grace)
	Grace = 200 * time.Millisecond

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inSlow, inStream := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		close(inSlow)
		time.Sleep(100 * time.Millisecond) // the stop arrives meanwhile
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		close(inStream)
		<-r.Context().Done()
	})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, mux) }()

	base := "http://" + ln.Addr().String()
	stream, err := http.Get(base + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	<-inStream

	got := make(chan int, 1)
	go func() {
		resp, err := http.Get(base + "/slow")
		if err != nil {
			got <- 0
			return
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		got <- resp.StatusCode
	}()
	<-inSlow
	stop()

	if code := <-got; code != http.StatusAccepted {
		t.Errorf("in-flight request got %d, want 202", code)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve didn't return after Grace with a stream open")
	}
}
