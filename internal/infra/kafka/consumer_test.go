package kafka

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/SizikovK/TripGo-MVP/internal/model"
)

const commandTopic = "commands"

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func TestProcessCommit(t *testing.T) {
	failure := errors.New("DLQ unavailable")
	for _, tc := range []struct {
		name                 string
		handleErr, commitErr error
	}{
		{name: "success"}, {name: "handler failure", handleErr: failure}, {name: "commit failure", commitErr: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			client := NewMockconsumerClient(ctrl)
			handler := NewMockhandler(ctrl)
			consumer := &Consumer{client: client, handler: handler, timeout: time.Second}
			record := &kgo.Record{Topic: commandTopic, Partition: 1, Offset: 2, Key: []byte("key"), Value: []byte("body"), Headers: []kgo.RecordHeader{{Key: "header", Value: []byte("value")}}}
			call := handler.EXPECT().Handle(gomock.Any(), model.Message{Topic: record.Topic, Partition: record.Partition, Offset: record.Offset, Key: record.Key, Value: record.Value, Headers: []model.Header{{Key: "header", Value: []byte("value")}}}).Return(tc.handleErr)
			if tc.handleErr == nil {
				client.EXPECT().CommitRecords(gomock.Any(), record).After(call).DoAndReturn(func(ctx context.Context, _ ...*kgo.Record) error {
					_, ok := ctx.Deadline()
					require.True(t, ok)
					return tc.commitErr
				})
			}
			err := consumer.process(context.Background(), record)
			if tc.handleErr != nil || tc.commitErr != nil {
				require.ErrorIs(t, err, failure)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestPartitionFailureRestoresOffset(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := NewMockconsumerClient(ctrl)
	handler := NewMockhandler(ctrl)
	record := &kgo.Record{Topic: commandTopic, Partition: 0, Offset: 5, LeaderEpoch: 2}
	handler.EXPECT().Handle(gomock.Any(), gomock.Any()).Return(errors.New("DLQ unavailable"))
	client.EXPECT().SetOffsets(map[string]map[int32]kgo.EpochOffset{commandTopic: {0: {Epoch: 2, Offset: 5}}})
	client.EXPECT().ResumeFetchPartitions(map[string][]int32{commandTopic: {0}})
	key := partitionKey{topic: commandTopic, partition: 0}
	ctx, cancel := context.WithCancel(context.Background())
	task := &partitionTask{cancel: cancel, done: make(chan struct{})}
	consumer := &Consumer{client: client, handler: handler, timeout: time.Second, slots: make(chan struct{}, 2), tasks: map[partitionKey]*partitionTask{key: task}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	consumer.jobs.Add(1)
	consumer.processPartition(ctx, key, task, []*kgo.Record{record, {Topic: commandTopic, Partition: 0, Offset: 6}})
	select {
	case <-task.done:
	default:
		t.Fatal("partition did not stop")
	}
}

func TestPartitionsRunIndependently(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := NewMockconsumerClient(ctrl)
	handler := NewMockhandler(ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	first := make(chan struct{})
	other := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	key0 := partitionKey{topic: commandTopic, partition: 0}
	key1 := partitionKey{topic: commandTopic, partition: 1}
	taskCtx0, stop0 := context.WithCancel(ctx)
	taskCtx1, stop1 := context.WithCancel(ctx)
	task0 := &partitionTask{cancel: stop0, done: make(chan struct{})}
	task1 := &partitionTask{cancel: stop1, done: make(chan struct{})}
	consumer := &Consumer{client: client, handler: handler, timeout: time.Second, slots: make(chan struct{}, 2), tasks: map[partitionKey]*partitionTask{key0: task0, key1: task1}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	client.EXPECT().ResumeFetchPartitions(gomock.Any()).Times(2)
	client.EXPECT().CommitRecords(gomock.Any(), gomock.Any()).Return(nil).Times(3)
	firstCall := handler.EXPECT().Handle(gomock.Any(), gomock.Cond(func(message model.Message) bool { return message.Partition == 0 && message.Offset == 0 })).DoAndReturn(func(context.Context, model.Message) error {
		close(first)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	})
	handler.EXPECT().Handle(gomock.Any(), gomock.Cond(func(message model.Message) bool { return message.Partition == 0 && message.Offset == 1 })).After(firstCall).Return(nil)
	handler.EXPECT().Handle(gomock.Any(), gomock.Cond(func(message model.Message) bool { return message.Partition == 1 })).DoAndReturn(func(context.Context, model.Message) error { close(other); return nil })
	consumer.jobs.Add(2)
	go consumer.processPartition(taskCtx0, key0, task0, []*kgo.Record{{Partition: 0, Offset: 0}, {Partition: 0, Offset: 1}})
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go consumer.processPartition(taskCtx1, key1, task1, []*kgo.Record{{Partition: 1}})
	go func() { consumer.jobs.Wait(); close(done) }()
	select {
	case <-other:
	case <-ctx.Done():
		t.Fatal("second partition blocked")
	}
	close(release)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestShutdownFinishesCurrentMessage(t *testing.T) {
	ctrl := gomock.NewController(t)
	client := NewMockconsumerClient(ctrl)
	handler := NewMockhandler(ctrl)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	active := make(chan struct{})
	polling := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	stopped := make(chan error, 1)
	first := &kgo.Record{Topic: commandTopic, Partition: 0, Offset: 0}
	fetches := kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: commandTopic, Partitions: []kgo.FetchPartition{{Partition: 0, Records: []*kgo.Record{first, {Topic: commandTopic, Partition: 0, Offset: 1}}}}}}}}
	initial := client.EXPECT().PollRecords(gomock.Any(), 100).Return(fetches)
	client.EXPECT().PollRecords(gomock.Any(), 100).After(initial).DoAndReturn(func(ctx context.Context, _ int) kgo.Fetches {
		close(polling)
		<-ctx.Done()
		close(canceled)
		return nil
	})
	client.EXPECT().PauseFetchPartitions(map[string][]int32{commandTopic: {0}}).Return(nil)
	client.EXPECT().ResumeFetchPartitions(map[string][]int32{commandTopic: {0}})
	client.EXPECT().AllowRebalance().Times(2)
	handler.EXPECT().Handle(gomock.Any(), gomock.Any()).DoAndReturn(func(messageCtx context.Context, _ model.Message) error {
		close(active)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		require.NoError(t, messageCtx.Err())
		return nil
	})
	client.EXPECT().CommitRecords(gomock.Any(), first).Return(nil)
	consumer := &Consumer{client: client, handler: handler, timeout: time.Second, slots: make(chan struct{}, 1), tasks: make(map[partitionKey]*partitionTask), done: make(chan struct{}), logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	consumer.Start(ctx)
	select {
	case <-active:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-polling:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() { stopped <- consumer.Shutdown(ctx) }()
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case err := <-stopped:
		t.Fatalf("stopped before message finished: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
