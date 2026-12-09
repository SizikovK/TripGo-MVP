package addposition

import (
	"context"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) Handle(ctx context.Context, input *pb.AddPositionRequest) (*pb.Position, error) {
	id, err := trip.ID(input.GetTripId())
	if err != nil {
		return nil, err
	}
	coordinates, err := trip.Coordinates(input.GetCoordinates())
	if err != nil {
		return nil, err
	}
	at, err := trip.Time(input.GetRecordedAt())
	data := model.PositionData{Coordinates: coordinates, RecordedAt: at}
	if err != nil {
		return nil, err
	}

	record, err := h.usecase.Execute(ctx, id, data)
	if err != nil {
		return nil, err
	}

	return trip.Position(record), nil
}
