package fetch_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/valise-dev/valise-cli/internal/fetch"
)

func TestGet(t *testing.T) {
	t.Parallel()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("plain")) // test server: the client reports failures
	}))
	t.Cleanup(plain.Close)

	var (
		mu       sync.Mutex
		gotAgent string
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/key", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAgent = r.Header.Get("User-Agent")
		mu.Unlock()
		_, _ = w.Write([]byte("key data")) // test server: the client reports failures
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/key", http.StatusFound)
	})
	mux.HandleFunc("/to-http", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/key", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	mux.HandleFunc("/missing", http.NotFound)
	mux.HandleFunc("/large", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 65))) // test server: the client reports failures
	})
	mux.HandleFunc("/large-chunked", func(w http.ResponseWriter, _ *http.Request) {
		for range 5 {
			_, _ = w.Write([]byte(strings.Repeat("x", 20))) // test server: the client reports failures
			w.(http.Flusher).Flush()
		}
	})
	mux.HandleFunc("/exact", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 64))) // test server: the client reports failures
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)

	client := fetch.New(fetch.Options{UserAgent: "valise/test", Limit: 64, Transport: server.Client().Transport})

	tests := []struct {
		name    string
		url     string
		want    string
		wantErr error
	}{
		{name: "https", url: server.URL + "/key", want: "key data"},
		{name: "redirect to https", url: server.URL + "/moved", want: "key data"},
		{name: "exactly the limit", url: server.URL + "/exact", want: strings.Repeat("x", 64)},
		{name: "http refused", url: plain.URL + "/key", wantErr: fetch.ErrNotHTTPS},
		{name: "no scheme refused", url: "example.invalid/key", wantErr: fetch.ErrNotHTTPS},
		{name: "file refused", url: "file:///etc/passwd", wantErr: fetch.ErrNotHTTPS},
		{name: "redirect to http refused", url: server.URL + "/to-http", wantErr: fetch.ErrNotHTTPS},
		{name: "not found", url: server.URL + "/missing", wantErr: fetch.ErrStatus},
		{name: "too large", url: server.URL + "/large", wantErr: fetch.ErrTooLarge},
		{name: "too large without length", url: server.URL + "/large-chunked", wantErr: fetch.ErrTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := client.Get(context.Background(), tt.url)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Get() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Get() error: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("Get() = %q, want %q", got, tt.want)
			}
		})
	}
	mu.Lock()
	agent := gotAgent
	mu.Unlock()
	if agent != "valise/test" {
		t.Errorf("User-Agent = %q, want %q", agent, "valise/test")
	}

	t.Run("redirect loop stops", func(t *testing.T) {
		if _, err := client.Get(context.Background(), server.URL+"/loop"); err == nil {
			t.Fatal("Get() error = nil, want one")
		}
	})
}

func TestGetCancelled(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		server.Close()
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := fetch.New(fetch.Options{Transport: server.Client().Transport})
	if _, err := client.Get(ctx, server.URL); !errors.Is(err, context.Canceled) {
		t.Errorf("Get() error = %v, want %v", err, context.Canceled)
	}
}

func TestGetTimeout(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		server.Close()
	})
	client := fetch.New(fetch.Options{Timeout: 50 * time.Millisecond, Transport: server.Client().Transport})
	if _, err := client.Get(context.Background(), server.URL); err == nil {
		t.Error("Get() error = nil, want a timeout")
	}
}
