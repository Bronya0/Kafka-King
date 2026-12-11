package backend

import (
	"app/backend/common"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestStartupPingPost(t *testing.T) {
	const path = "/api/kingTool/ping"
	var received atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Store(true)
		if r.Method != http.MethodPost || r.URL.Path != path {
			t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.Path, path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		var got map[string]string
		want := map[string]string{"name": common.AppName, "version": common.Version, "platform": runtime.GOOS}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode POST body: %v", err)
		} else if !maps.Equal(got, want) {
			t.Errorf("POST body = %v, want %v", got, want)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	if err := NewApp().sendStartupPing(t.Context(), server.URL+path, startupPingTimeout); err != nil {
		t.Fatalf("startup ping: %v", err)
	}
	if !received.Load() {
		t.Fatal("server did not receive the startup ping")
	}
}

func TestStartupPingRejectsUntrustedTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("startup ping reached the untrusted HTTPS server")
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	err := NewApp().sendStartupPing(t.Context(), server.URL, startupPingTimeout)
	var certErr *tls.CertificateVerificationError
	if !errors.As(err, &certErr) {
		t.Fatalf("startup ping error = %v, want a TLS certificate verification error", err)
	}
}

func TestStartupPingTimesOut(t *testing.T) {
	url, started := stallingPingServer(t)
	done := make(chan error, 1)
	go func() {
		done <- NewApp().sendStartupPing(t.Context(), url, 500*time.Millisecond)
	}()
	assertPingError(t, done, context.DeadlineExceeded)
	select {
	case <-started:
	default:
		t.Fatal("server did not send response headers before the ping timed out")
	}
}

func TestStartupPingCancellation(t *testing.T) {
	for _, source := range []string{"Wails context", "shutdown"} {
		t.Run(source, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			a := NewApp()
			a.Start(ctx)
			url, started := stallingPingServer(t)
			done := make(chan error, 1)
			go func() {
				done <- a.sendStartupPing(ctx, url, 30*time.Second)
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("server did not receive the startup ping")
			}
			if source == "shutdown" {
				a.Shutdown(ctx)
			} else {
				cancel()
			}
			assertPingError(t, done, context.Canceled)
		})
	}
}

func TestStartupPingAfterShutdown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("server received a startup ping after shutdown")
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	a := NewApp()
	a.Shutdown(t.Context())
	a.Start(t.Context())
	if err := a.sendStartupPing(t.Context(), server.URL, startupPingTimeout); !errors.Is(err, context.Canceled) {
		t.Fatalf("startup ping error = %v, want context.Canceled", err)
	}
}

func stallingPingServer(t *testing.T) (string, <-chan struct{}) {
	t.Helper()
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Send the response headers but leave the body unfinished.
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		select {
		case <-r.Context().Done():
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, started
}

func assertPingError(t *testing.T, done <-chan error, want error) {
	t.Helper()
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Fatalf("startup ping error = %v, want %v", err, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("startup ping did not return after %v", want)
	}
}
