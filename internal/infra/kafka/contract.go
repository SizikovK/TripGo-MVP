//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package kafka

package kafka

import (
	"context"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type handler interface {
	Handle(context.Context, model.Message) error
}

type consumerClient interface {
	PollRecords(context.Context, int) kgo.Fetches
	CommitRecords(context.Context, ...*kgo.Record) error
	AllowRebalance()
	PauseFetchPartitions(map[string][]int32) map[string][]int32
	ResumeFetchPartitions(map[string][]int32)
	SetOffsets(map[string]map[int32]kgo.EpochOffset)
	CloseAllowingRebalance()
}
