//go:build integration

package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func startRuntime(t *testing.T, handler http.Handler, timeout time.Duration) (*http.Server, context.CancelFunc, string) {
	t.Helper()
	server, cancel := newServer("127.0.0.1:0", handler, timeout)
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		cancel()
		server.Close()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	return server, cancel, "http://" + listener.Addr().String()
}
func awaitRuntime[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("runtime event timed out")
		var zero T
		return zero
	}
}
func runtimeRequest(url string) <-chan error {
	done := make(chan error, 1)
	go func() {
		response, err := http.Get(url)
		if err == nil {
			_, err = io.Copy(io.Discard, response.Body)
			response.Body.Close()
		}
		done <- err
	}()
	return done
}
func TestBI10_RuntimeRequestDeadline(t *testing.T) {
	observed := make(chan error, 1)
	_, _, url := startRuntime(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); !ok {
			observed <- errors.New("missing request deadline")
			return
		}
		<-r.Context().Done()
		observed <- r.Context().Err()
		w.WriteHeader(http.StatusServiceUnavailable)
	}), 25*time.Millisecond)
	done := runtimeRequest(url)
	if err := awaitRuntime(t, observed); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := awaitRuntime(t, done); err != nil {
		t.Fatal(err)
	}
}
func TestBI10_RuntimeShutdownCancelsAfterGrace(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan error, 1)
	server, cancel, url := startRuntime(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		cancelled <- r.Context().Err()
	}), time.Minute)
	requestDone := runtimeRequest(url)
	awaitRuntime(t, entered)
	if err := shutdownServer(server, cancel, 25*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := awaitRuntime(t, cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// 接続自体も終了し、クライアントが処理中の応答を待ち続けない。
	_ = awaitRuntime(t, requestDone)
}
func TestBI10_RuntimeShutdownAllowsCompletion(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	completed := make(chan error, 1)
	server, cancel, url := startRuntime(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- r.Context()
		<-release
		completed <- r.Context().Err()
		w.WriteHeader(http.StatusNoContent)
	}), time.Minute)
	requestDone := runtimeRequest(url)
	active := awaitRuntime(t, entered)
	// Shutdown が新規接続の受付を止めた通知を使い、猶予中のリクエストを明示的に完了させる。
	stopping := make(chan struct{})
	server.RegisterOnShutdown(func() { close(stopping) })
	done := make(chan error, 1)
	go func() { done <- shutdownServer(server, cancel, 2*time.Second) }()
	awaitRuntime(t, stopping)
	select {
	case <-active.Done():
		t.Fatal("handler cancelled before grace")
	default:
	}
	close(release)
	if err := awaitRuntime(t, completed); err != nil {
		t.Fatal(err)
	}
	if err := awaitRuntime(t, requestDone); err != nil {
		t.Fatal(err)
	}
	if err := awaitRuntime(t, done); err != nil {
		t.Fatal(err)
	}
}
