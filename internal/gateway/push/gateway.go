package push

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/push/v1"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type Gateway struct {
	client     client
	connection *grpc.ClientConn
	timeout    time.Duration
	logger     *slog.Logger
	traces     trace.TracerProvider
	duration   metric.Float64Histogram
}

func New(endpoint string, timeout time.Duration, logger *slog.Logger, traces trace.TracerProvider, meters metric.MeterProvider) (*Gateway, error) {
	duration, err := meters.Meter("tripgo.push").Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}

	connection, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableRetry())
	if err != nil {
		return nil, fmt.Errorf("create push connection: %w", err)
	}

	return &Gateway{client: pb.NewPushServiceClient(connection), timeout: timeout, logger: logger, traces: traces, duration: duration, connection: connection}, nil
}

func (g *Gateway) RequestPosition(ctx context.Context, request model.PositionRequest) error {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	method := pb.PushService_SendPush_FullMethodName
	ctx, span := g.traces.Tracer("tripgo.push").Start(ctx, method, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	started := time.Now()
	_, err := g.client.SendPush(ctx, &pb.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: request.DriverID.String(), Kind: pb.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": request.TripID.String()},
	})
	code := status.Code(err)
	attrs := []attribute.KeyValue{attribute.String("rpc.method", method), attribute.Int("rpc.grpc.status_code", int(code))}
	g.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attrs...))
	span.SetAttributes(attrs...)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, code.String())
		g.logger.DebugContext(ctx, "push gRPC failed", "grpc_code", code.String())
		return fmt.Errorf("send position request (%s): %w", code.String(), err)
	}
	return nil
}

func (g *Gateway) Close() {
	if g.connection != nil {
		_ = g.connection.Close()
	}
}
