package finish

import (
	"context"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip"
)

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) Handle(ctx context.Context, input *pb.FinishTripRequest) (*pb.Trip, error) {
	id, err := trip.ID(input.GetTripId())
	if err != nil {
		return nil, err
	}

	record, err := h.usecase.Execute(ctx, id)
	if err != nil {
		return nil, err
	}

	return trip.Trip(record), nil
}
