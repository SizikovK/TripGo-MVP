//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package tripcommands_test

package tripcommands

import (
	"context"

	"github.com/google/uuid"

	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type creator interface {
	Execute(context.Context, model.CreateTrip) (model.Trip, error)
}
type repository interface {
	CommandProcessed(context.Context, uuid.UUID) (bool, error)
	SaveCommand(context.Context, uuid.UUID, uuid.UUID) error
}
type transactions interface {
	Do(context.Context, func(context.Context) error) error
}
type publisher interface {
	Publish(context.Context, model.Message) error
}
type metrics interface{ Consumed(context.Context, string) }
