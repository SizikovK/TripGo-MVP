package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric"

	"github.com/SizikovK/TripGo-MVP/internal/config"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type partitionTask struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type partitionKey struct {
	topic     string
	partition int32
}

type Consumer struct {
	client       consumerClient
	handler      handler
	logger       *slog.Logger
	timeout      time.Duration
	slots        chan struct{}
	mu           sync.Mutex
	commits      sync.Mutex
	jobs         sync.WaitGroup
	tasks        map[partitionKey]*partitionTask
	cancel       context.CancelFunc
	done         chan struct{}
	registration metric.Registration
}

func NewConsumer(cfg *config.Config, handler handler, logger *slog.Logger, meters metric.MeterProvider) (*Consumer, error) {
	consumer := &Consumer{handler: handler, logger: logger, timeout: cfg.BrokerRequestTimeout, slots: make(chan struct{}, int(cfg.ConsumerWorkers)), tasks: make(map[partitionKey]*partitionTask), done: make(chan struct{})}
	client, err := kgo.NewClient(
		kgo.SeedBrokers(cfg.BrokerBrokers...), kgo.ConsumerGroup(cfg.ConsumerGroup),
		kgo.ConsumeTopics(cfg.TripCommandsTopic), kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), kgo.DialTimeout(cfg.BrokerRequestTimeout),
		kgo.RequestTimeoutOverhead(cfg.BrokerRequestTimeout),
		kgo.OnPartitionsRevoked(consumer.revoke), kgo.OnPartitionsLost(consumer.revoke),
	)
	if err != nil {
		return nil, fmt.Errorf("create Kafka consumer: %w", err)
	}
	consumer.client = client
	meter := meters.Meter("tripgo.kafka")
	gauge, err := meter.Int64ObservableGauge("tripgo.consumer.lag")
	if err != nil {
		client.Close()
		return nil, err
	}
	admin := kadm.NewClient(client)
	consumer.registration, err = meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, cfg.BrokerRequestTimeout)
		defer cancel()
		groups, err := admin.Lag(ctx, cfg.ConsumerGroup)
		if err != nil {
			logger.DebugContext(ctx, "consumer lag unavailable", "error", err)
			return nil
		}
		var lag int64
		for _, group := range groups {
			if group.DescribeErr != nil || group.FetchErr != nil {
				continue
			}
			for topic, partitions := range group.Lag {
				if topic != cfg.TripCommandsTopic {
					continue
				}
				for _, partition := range partitions {
					if partition.Err == nil {
						lag += max(0, partition.Lag)
					}
				}
			}
		}
		observer.ObserveInt64(gauge, lag)
		return nil
	}, gauge)
	if err != nil {
		client.Close()
		return nil, err
	}
	return consumer, nil
}

func (c *Consumer) Start(ctx context.Context) {
	ctx, c.cancel = context.WithCancel(ctx)
	go func() { defer close(c.done); c.run(ctx) }()
}

func (c *Consumer) run(ctx context.Context) {
	defer func() { c.revoke(ctx, nil, nil); c.jobs.Wait() }()
	for ctx.Err() == nil {
		fetches := c.client.PollRecords(ctx, 100)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			c.client.AllowRebalance()
			return
		}
		for _, failure := range fetches.Errors() {
			c.logger.WarnContext(ctx, "Kafka fetch failed", "topic", failure.Topic, "partition", failure.Partition, "error", failure.Err)
		}

		fetches.EachPartition(func(partition kgo.FetchTopicPartition) {
			if len(partition.Records) == 0 {
				return
			}
			key := partitionKey{topic: partition.Topic, partition: partition.Partition}
			c.client.PauseFetchPartitions(map[string][]int32{key.topic: {key.partition}})
			taskCtx, cancel := context.WithCancel(ctx)
			task := &partitionTask{cancel: cancel, done: make(chan struct{})}
			c.mu.Lock()
			c.tasks[key] = task
			c.mu.Unlock()
			c.jobs.Add(1)
			go c.processPartition(taskCtx, key, task, partition.Records)
		})
		c.client.AllowRebalance()
	}
}

func (c *Consumer) processPartition(ctx context.Context, key partitionKey, task *partitionTask, records []*kgo.Record) {
	defer c.jobs.Done()
	defer func() {
		task.cancel()
		c.mu.Lock()
		if c.tasks[key] == task {
			delete(c.tasks, key)
		}
		c.mu.Unlock()
		c.client.ResumeFetchPartitions(map[string][]int32{key.topic: {key.partition}})
		close(task.done)
	}()
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-c.slots }()

	for _, record := range records {
		if ctx.Err() != nil {
			return
		}
		if err := c.process(context.WithoutCancel(ctx), record); err != nil {
			c.logger.ErrorContext(ctx, "Kafka record not acknowledged", "topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "error", err)
			if ctx.Err() == nil {
				c.commits.Lock()
				c.client.SetOffsets(map[string]map[int32]kgo.EpochOffset{record.Topic: {record.Partition: {Epoch: record.LeaderEpoch, Offset: record.Offset}}})
				c.commits.Unlock()
			}
			return
		}
	}
}

func (c *Consumer) revoke(_ context.Context, _ *kgo.Client, partitions map[string][]int32) {
	c.mu.Lock()
	var tasks []*partitionTask
	for key, task := range c.tasks {
		selected := partitions == nil
		for _, partition := range partitions[key.topic] {
			if partition == key.partition {
				selected = true
			}
		}
		if selected {
			task.cancel()
			tasks = append(tasks, task)
		}
	}
	c.mu.Unlock()
	for _, task := range tasks {
		<-task.done
	}
}

func (c *Consumer) process(ctx context.Context, record *kgo.Record) error {
	message := model.Message{Topic: record.Topic, Partition: record.Partition, Offset: record.Offset, Key: record.Key, Value: record.Value}
	for _, header := range record.Headers {
		message.Headers = append(message.Headers, model.Header{Key: header.Key, Value: header.Value})
	}
	if err := c.handler.Handle(ctx, message); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	c.commits.Lock()
	defer c.commits.Unlock()
	return c.client.CommitRecords(ctx, record)
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	if c.cancel != nil {
		c.cancel()
		select {
		case <-c.done:
		case <-ctx.Done():
			return fmt.Errorf("stop Kafka consumer: %w", ctx.Err())
		}
	}
	return nil
}

func (c *Consumer) Close() error {
	var err error
	if c.registration != nil {
		err = c.registration.Unregister()
	}
	c.client.CloseAllowingRebalance()
	return err
}
