package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/hisho-123/random_typing_backend/internal/adapter/httpapi"
	"github.com/hisho-123/random_typing_backend/internal/adapter/postgres"
	"github.com/hisho-123/random_typing_backend/internal/adapter/security"
	"github.com/hisho-123/random_typing_backend/internal/usecase"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("API startup or shutdown failed")
		os.Exit(1)
	}
}
func run(logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	clock := security.RealClock{}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("DATABASE_URL is required")
	}
	var prefixes []netip.Prefix
	for _, s := range strings.Split(os.Getenv("TRUSTED_PROXY_CIDRS"), ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(s))
		if err != nil {
			return fmt.Errorf("invalid TRUSTED_PROXY_CIDRS")
		}
		prefixes = append(prefixes, p)
	}
	passwords, err := security.LoadPasswords(os.Getenv("PASSWORD_BLOCKLIST_FILE"))
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	store, err := postgres.Open(startup, databaseURL, clock)
	if err != nil {
		return err
	}
	defer store.DB.Close()
	if err = store.Migrate(startup); err != nil {
		return err
	}
	service, err := usecase.New(store, passwords, security.Tokens{}, clock)
	if err != nil {
		return err
	}
	handler, err := httpapi.New(service, security.NewLimiter(), httpapi.Config{PublicOrigin: os.Getenv("PUBLIC_ORIGIN"), TrustedProxies: prefixes, Logger: logger})
	if err != nil {
		return err
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	server, cancelActive := newServer(addr, handler, 20*time.Second)
	defer cancelActive()
	defer server.Close()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	errs := make(chan error, 1)
	go func() { errs <- server.Serve(listener) }()
	// 保守処理も専用の短い期限を持ち、DB 障害による停止待ちの無期限化を避ける。
	cleanup := func() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if store.DeleteExpiredSessions(c) != nil {
			logger.Warn("expired session cleanup failed")
		}
	}
	cleanup()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	logger.Info("API started")
	for {
		select {
		case <-ctx.Done():
			return shutdownServer(server, cancelActive, 10*time.Second)
		case err := <-errs:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ticker.C:
			cleanup()
		}
	}
}

func newServer(addr string, handler http.Handler, requestTimeout time.Duration) (*http.Server, context.CancelFunc) {
	// シグナル受信と処理中リクエストの取消を分け、まず通常完了の猶予を与える。
	active, cancelActive := context.WithCancel(context.Background())
	bounded := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ソケットの WriteTimeout だけでは DB のロック待ちが止まらないため、DB に届く context に期限を持たせる。
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
	return &http.Server{Addr: addr, Handler: bounded, BaseContext: func(net.Listener) context.Context { return active }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 * 1024}, cancelActive
}

func shutdownServer(server *http.Server, cancelActive context.CancelFunc, grace time.Duration) error {
	defer cancelActive()
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		// 猶予後は DB 待機も取消し、Shutdown が閉じない処理中の接続を確実に閉じる。
		cancelActive()
		return errors.Join(err, server.Close())
	}
	return nil
}
