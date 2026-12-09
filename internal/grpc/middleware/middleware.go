package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SizikovK/TripGo-MVP/internal/grpc/domainerror"
)

func Recover(ctx context.Context, request any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (response any, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("gRPC panic: %v", value)
		}
	}()
	return next(ctx, request)
}

func New(logger *slog.Logger, traces trace.TracerProvider, meters metric.MeterProvider, timeout time.Duration) (grpc.UnaryServerInterceptor, error) {
	duration, err := meters.Meter("tripgo.grpc").Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		ctx, span := traces.Tracer("tripgo.grpc").Start(ctx, info.FullMethod, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		started := time.Now()
		response, original := next(ctx, request)
		result := domainerror.From(original)
		code := status.Code(result)
		attrs := []attribute.KeyValue{attribute.String("rpc.method", info.FullMethod), attribute.Int("rpc.grpc.status_code", int(code))}
		span.SetAttributes(attrs...)
		if original != nil {
			span.RecordError(original)
			span.SetStatus(otelcodes.Error, code.String())
			if code == codes.Internal {
				logger.ErrorContext(ctx, "gRPC request failed", "error", original)
			}
		}
		duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
		logger.InfoContext(ctx, "gRPC request handled", "method", info.FullMethod, "status", code.String())
		return response, result
	}, nil
}
