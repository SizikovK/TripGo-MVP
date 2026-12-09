package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type Producer struct {
	client   *kgo.Client
	timeout  time.Duration
	duration metric.Float64Histogram
}

func NewProducer(brokers []string, timeout time.Duration, meters metric.MeterProvider) (*Producer, error) {
	duration, err := meters.Meter("tripgo.kafka").Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.DisableIdempotentWrite(), kgo.RecordRetries(0), kgo.RecordDeliveryTimeout(timeout), kgo.RequestTimeoutOverhead(timeout), kgo.DialTimeout(timeout))
	if err != nil {
		return nil, fmt.Errorf("create Kafka producer: %w", err)
	}
	return &Producer{client: client, timeout: timeout, duration: duration}, nil
}

func (p *Producer) Publish(ctx context.Context, message model.Message) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	record := &kgo.Record{Topic: message.Topic, Key: message.Key, Value: message.Value}
	for _, header := range message.Headers {
		record.Headers = append(record.Headers, kgo.RecordHeader{Key: header.Key, Value: header.Value})
	}
	started := time.Now()
	err := p.client.ProduceSync(ctx, record).FirstErr()
	p.duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", message.Topic)))
	if err != nil {
		return fmt.Errorf("publish Kafka record: %w", err)
	}
	return nil
}

func (p *Producer) Close() { p.client.Close() }
