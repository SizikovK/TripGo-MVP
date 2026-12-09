//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package events_test

package events

import (
	"context"

	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type publisher interface {
	Publish(context.Context, model.Message) error
}
type metrics interface{ Published(context.Context, string) }
