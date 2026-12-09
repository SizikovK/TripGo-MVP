package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"google.golang.org/grpc"

	"github.com/SizikovK/TripGo-MVP/internal/config"
	"github.com/SizikovK/TripGo-MVP/internal/container"
)

func main() {
	if err := run(); err != nil {
		logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", "trip-service", "trace_id", "", "span_id", "")
		logger.Error("service stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	stopped := make(chan struct{})
	defer close(stopped)
	cfg, err := config.New()
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	app, err := container.New(ctx, cfg)
	if err != nil {
		return fmt.Errorf("initialize service: %w", err)
	}

	cleanupCtx := context.WithoutCancel(ctx)
	defer func() {
		if err := app.Close(cleanupCtx); err != nil {
			app.Logger.WarnContext(ctx, "cleanup failed", "error", err)
		}
	}()
	app.Logger.InfoContext(ctx, "service started", "addr", app.Server.Addr)
	app.Start(context.WithoutCancel(ctx))
	serverErrors := make(chan error, 2)
	go func() { serverErrors <- app.Server.ListenAndServe() }()
	go func() { serverErrors <- app.GRPC.Serve(app.GRPCListener) }()
	select {
	case err := <-serverErrors:
		if !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, grpc.ErrServerStopped) {
			return fmt.Errorf("serve: %w", err)
		}

		return nil
	case <-ctx.Done():
		app.Logger.InfoContext(ctx, "service stopping")
		go func() {
			timer := time.NewTimer(cfg.ShutdownTimeout)
			defer timer.Stop()
			select {
			case <-stopped:
				return
			case <-timer.C:
				app.Logger.Error("shutdown timeout")
				os.Exit(1)
			}
		}()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		cleanupCtx = shutdownCtx
		grpcStopped := make(chan struct{})
		go func() { app.GRPC.GracefulStop(); close(grpcStopped) }()
		if err := app.Server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown HTTP: %w", err)
		}

		select {
		case <-grpcStopped:
		case <-shutdownCtx.Done():
			app.GRPC.Stop()
			return fmt.Errorf("shutdown gRPC: %w", shutdownCtx.Err())
		}
		app.Logger.InfoContext(shutdownCtx, "HTTP and gRPC servers stopped")
		return nil
	}
}
