package middleware_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SizikovK/TripGo-MVP/internal/grpc/middleware"
)

func TestTelemetryAndRecovery(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "panic"}[panics], func(t *testing.T) {
			reader := sdkmetric.NewManualReader()
			meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
			exporter := tracetest.NewInMemoryExporter()
			traces := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
			t.Cleanup(func() {
				require.NoError(t, meters.Shutdown(context.Background()))
				require.NoError(t, traces.Shutdown(context.Background()))
			})
			interceptor, err := middleware.New(slog.New(slog.NewTextHandler(io.Discard, nil)), traces, meters, time.Second)
			require.NoError(t, err)
			info := &grpc.UnaryServerInfo{FullMethod: "/trip/GetTrip"}
			_, err = interceptor(context.Background(), nil, info, func(ctx context.Context, request any) (any, error) {
				return middleware.Recover(ctx, request, info, func(ctx context.Context, _ any) (any, error) {
					_, ok := ctx.Deadline()
					require.True(t, ok)
					if panics {
						panic("secret")
					}
					return "ok", nil
				})
			})
			expected := codes.OK
			if panics {
				expected = codes.Internal
				require.NotContains(t, err.Error(), "secret")
			}
			require.Equal(t, expected, status.Code(err))
			spans := exporter.GetSpans()
			require.Len(t, spans, 1)
			attrs := attribute.NewSet(spans[0].Attributes...)
			method, _ := attrs.Value("rpc.method")
			require.Equal(t, info.FullMethod, method.AsString())
			code, _ := attrs.Value("rpc.grpc.status_code")
			require.Equal(t, int64(expected), code.AsInt64())
			if panics {
				require.Equal(t, otelcodes.Error, spans[0].Status.Code)
			}
			var data metricdata.ResourceMetrics
			require.NoError(t, reader.Collect(context.Background(), &data))
			require.Len(t, data.ScopeMetrics, 1)
			histogram := data.ScopeMetrics[0].Metrics[0].Data.(metricdata.Histogram[float64])
			require.Len(t, histogram.DataPoints, 1)
			require.Equal(t, uint64(1), histogram.DataPoints[0].Count)
			value, _ := histogram.DataPoints[0].Attributes.Value("rpc.grpc.status_code")
			require.Equal(t, int64(expected), value.AsInt64())
		})
	}
}
