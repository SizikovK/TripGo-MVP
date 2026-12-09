package telemetry

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestMessagingMetrics(t *testing.T) {
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(ctx)) })
	metrics, err := NewMessaging(provider.Meter("test"))
	require.NoError(t, err)
	for _, result := range []string{"ok", "error"} {
		metrics.Published(ctx, result)
	}
	for _, result := range []string{"ok", "duplicate", "dlq"} {
		metrics.Consumed(ctx, result)
	}
	var data metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &data))
	found := map[string]bool{}
	for _, scope := range data.ScopeMetrics {
		for _, metric := range scope.Metrics {
			found[metric.Name] = true
			sum := metric.Data.(metricdata.Sum[int64])
			require.True(t, sum.IsMonotonic)
			for _, point := range sum.DataPoints {
				require.Equal(t, int64(1), point.Value)
				result, ok := point.Attributes.Value("result")
				require.True(t, ok)
				if metric.Name == "tripgo.events.published" {
					require.Contains(t, []string{"ok", "error"}, result.AsString())
					eventType, _ := point.Attributes.Value("event_type")
					require.Equal(t, "trip.completed", eventType.AsString())
				} else {
					require.Contains(t, []string{"ok", "duplicate", "dlq"}, result.AsString())
				}
			}
		}
	}
	require.Len(t, found, 2)
}
