//go:build integration

package trip_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/joho/godotenv"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/SizikovK/TripGo-MVP/internal/config"
	"github.com/SizikovK/TripGo-MVP/internal/consumer/tripcommands"
	"github.com/SizikovK/TripGo-MVP/internal/gateway/events"
	"github.com/SizikovK/TripGo-MVP/internal/infra/kafka"
	"github.com/SizikovK/TripGo-MVP/internal/infra/postgres/transaction"
	"github.com/SizikovK/TripGo-MVP/internal/infra/telemetry"
	"github.com/SizikovK/TripGo-MVP/internal/model"
	"github.com/SizikovK/TripGo-MVP/internal/repository/trip"
	"github.com/SizikovK/TripGo-MVP/internal/usecase/trip/create"
	"github.com/SizikovK/TripGo-MVP/internal/usecase/trip/finish"
)

const (
	latitudeField  = "latitude"
	longitudeField = "longitude"
)

type commandResults struct{ results chan string }

func (m commandResults) Consumed(_ context.Context, result string) { m.results <- result }
func (m commandResults) Published(context.Context, string)         {}

func TestKafkaCommandsAndEvents(t *testing.T) {
	ctx, pool := testPool(t)
	brokers := os.Getenv("TEST_BROKER_BROKERS")
	if brokers == "" {
		brokers = os.Getenv("BROKER_BROKERS")
	}
	if brokers == "" {
		env, err := godotenv.Read("../../../.env")
		require.NoError(t, err)
		brokers = env["BROKER_BROKERS"]
	}
	require.NotEmpty(t, brokers, "BROKER_BROKERS or TEST_BROKER_BROKERS is required")
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg := &config.Config{BrokerBrokers: strings.Split(brokers, ","), BrokerRequestTimeout: 5 * time.Second, ConsumerWorkers: 2, ConsumerGroup: "test-" + suffix, TripCommandsTopic: "commands-" + suffix, TripEventsTopic: "events-" + suffix, TripCommandsDLQTopic: "dlq-" + suffix}
	client, err := kgo.NewClient(kgo.SeedBrokers(cfg.BrokerBrokers...), kgo.RecordPartitioner(kgo.ManualPartitioner()))
	require.NoError(t, err)
	t.Cleanup(client.Close)
	admin := kadm.NewClient(client)
	topics := []string{cfg.TripCommandsTopic, cfg.TripEventsTopic, cfg.TripCommandsDLQTopic}
	created, err := admin.CreateTopics(ctx, 2, 1, nil, topics...)
	require.NoError(t, err)
	require.NoError(t, created.Error())
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := admin.DeleteTopics(cleanup, topics...)
		require.NoError(t, err)
	})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	metricReader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(metricReader))
	t.Cleanup(func() { require.NoError(t, meters.Shutdown(context.Background())) })
	repository := trip.New(pool)
	tx := transaction.New(pool, time.Second)
	tripMetrics, err := telemetry.NewTrips(meters.Meter("test"), repository.CountActive, time.Second, logger)
	require.NoError(t, err)
	producer, err := kafka.NewProducer(cfg.BrokerBrokers, cfg.BrokerRequestTimeout, meters)
	require.NoError(t, err)
	t.Cleanup(producer.Close)
	results := commandResults{results: make(chan string, 10)}
	creator := create.New(repository, tx, logger, tripMetrics)
	handler := tripcommands.New(creator, repository, tx, producer, results, logger, cfg.TripCommandsDLQTopic, 5*time.Second)
	consumer, err := kafka.NewConsumer(cfg, handler, logger, meters)
	require.NoError(t, err)
	consumer.Start(ctx)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, consumer.Shutdown(cleanup))
		require.NoError(t, consumer.Close())
	})

	driver := uuid.New()
	commandID := uuid.New()
	body := func(id, driver uuid.UUID) []byte {
		value, err := json.Marshal(map[string]any{"command_id": id, "user_id": uuid.New(), "driver_id": driver, "start_point": map[string]float64{latitudeField: 1, longitudeField: 2}, "end_point": map[string]float64{latitudeField: 3, longitudeField: 4}, "price": 100, "issued_at": time.Now().UTC()})
		require.NoError(t, err)
		return value
	}
	command := body(commandID, driver)
	secondDriver := uuid.New()
	records := []*kgo.Record{
		{Topic: cfg.TripCommandsTopic, Partition: 0, Key: []byte(driver.String()), Value: command},
		{Topic: cfg.TripCommandsTopic, Partition: 0, Key: []byte(driver.String()), Value: command},
		{Topic: cfg.TripCommandsTopic, Partition: 0, Key: []byte(driver.String()), Value: []byte("broken")},
		{Topic: cfg.TripCommandsTopic, Partition: 0, Key: []byte(secondDriver.String()), Value: body(uuid.New(), secondDriver)},
	}
	for _, record := range records {
		record.Headers = []kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}}
	}
	require.NoError(t, client.ProduceSync(ctx, records...).FirstErr())
	for _, expected := range []string{"ok", "duplicate", "dlq", "ok"} {
		select {
		case result := <-results.results:
			require.Equal(t, expected, result)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE driver_id=$1", driver).Scan(&count))
	require.Equal(t, 1, count)
	var tripID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "SELECT trip_id FROM processed_commands WHERE command_id=$1", commandID).Scan(&tripID))
	finisher := finish.New(repository, tx, logger, tripMetrics, events.New(producer, results, cfg.TripEventsTopic))
	_, err = finisher.Execute(ctx, tripID)
	require.NoError(t, err)

	reader, err := kgo.NewClient(kgo.SeedBrokers(cfg.BrokerBrokers...), kgo.ConsumeTopics(cfg.TripCommandsDLQTopic, cfg.TripEventsTopic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	require.NoError(t, err)
	defer reader.Close()
	seen := map[string]bool{}
	for len(seen) < 2 {
		fetches := reader.PollRecords(ctx, 10)
		require.NoError(t, fetches.Err())
		fetches.EachRecord(func(record *kgo.Record) {
			seen[record.Topic] = true
			if record.Topic == cfg.TripCommandsDLQTopic {
				require.Equal(t, []byte("broken"), record.Value)
				headers := map[string]string{}
				for _, header := range record.Headers {
					headers[header.Key] = string(header.Value)
				}
				for _, key := range []string{"dlq.reason", "dlq.error", "dlq.original_topic", "dlq.original_partition", "dlq.original_offset", "dlq.occurred_at"} {
					require.NotEmpty(t, headers[key])
				}
				require.Equal(t, cfg.TripCommandsTopic, headers["dlq.original_topic"])
			} else {
				var event events.CompletedEvent
				require.NoError(t, json.Unmarshal(record.Value, &event))
				require.Equal(t, tripID.String(), event.TripID)
				require.Equal(t, event.TripID, string(record.Key))
			}
		})
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		groups, err := admin.Lag(ctx, cfg.ConsumerGroup)
		require.NoError(t, err)
		group := groups[cfg.ConsumerGroup]
		if group.Error() == nil && len(group.Lag[cfg.TripCommandsTopic]) > 0 {
			var lag int64
			for _, partition := range group.Lag[cfg.TripCommandsTopic] {
				lag += partition.Lag
			}
			if lag == 0 {
				break
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	var collected metricdata.ResourceMetrics
	require.NoError(t, metricReader.Collect(ctx, &collected))
	found := false
	for _, scope := range collected.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name == "tripgo.consumer.lag" {
				gauge := metric.Data.(metricdata.Gauge[int64])
				require.Len(t, gauge.DataPoints, 1)
				require.Zero(t, gauge.DataPoints[0].Value)
				found = true
			}
		}
	}
	require.True(t, found, "consumer lag must be exported")
}

func TestCommandRollback(t *testing.T) {
	ctx, pool := testPool(t)
	repository := trip.New(pool)
	tx := transaction.New(pool, time.Second)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	metrics, err := telemetry.NewTrips(noop.NewMeterProvider().Meter("test"), repository.CountActive, time.Second, logger)
	require.NoError(t, err)
	creator := create.New(repository, tx, logger, metrics)
	driver := uuid.New()
	err = tx.Do(ctx, func(ctx context.Context) error {
		_, err := creator.Execute(ctx, model.CreateTrip{UserID: uuid.New(), DriverID: driver})
		if err != nil {
			return err
		}
		return repository.SaveCommand(ctx, uuid.New(), uuid.Nil)
	})
	require.Error(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE driver_id=$1", driver).Scan(&count))
	require.Zero(t, count)
}

type discardMessages struct{}

func (discardMessages) Publish(context.Context, model.Message) error { return nil }

func TestConcurrentInbox(t *testing.T) {
	ctx, pool := testPool(t)
	repository := trip.New(pool)
	tx := transaction.New(pool, time.Second)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	metrics, err := telemetry.NewTrips(noop.NewMeterProvider().Meter("test"), repository.CountActive, time.Second, logger)
	require.NoError(t, err)
	results := commandResults{results: make(chan string, 2)}
	handler := tripcommands.New(create.New(repository, tx, logger, metrics), repository, tx, discardMessages{}, results, logger, "dlq", 5*time.Second)
	id, driver := uuid.New(), uuid.New()
	body, err := json.Marshal(map[string]any{"command_id": id, "user_id": uuid.New(), "driver_id": driver, "start_point": map[string]float64{latitudeField: 0, longitudeField: 0}, "end_point": map[string]float64{latitudeField: 0, longitudeField: 0}, "price": 100, "issued_at": time.Now().UTC()})
	require.NoError(t, err)
	message := model.Message{Topic: "commands", Key: []byte(driver.String()), Value: body}
	start := make(chan struct{})
	failures := make(chan error, 2)
	for range 2 {
		go func() { <-start; failures <- handler.Handle(ctx, message) }()
	}
	close(start)
	for range 2 {
		require.NoError(t, <-failures)
	}
	require.ElementsMatch(t, []string{"ok", "duplicate"}, []string{<-results.results, <-results.results})
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM trips WHERE driver_id=$1", driver).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM processed_commands WHERE command_id=$1", id).Scan(&count))
	require.Equal(t, 1, count)
}
