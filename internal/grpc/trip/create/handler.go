package create

import (
	"context"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip"
)

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) Handle(ctx context.Context, input *pb.CreateTripRequest) (*pb.Trip, error) {
	data, err := trip.Create(input)
	if err != nil {
		return nil, err
	}

	record, err := h.usecase.Execute(ctx, data)
	if err != nil {
		return nil, err
	}

	return trip.Trip(record), nil
}
