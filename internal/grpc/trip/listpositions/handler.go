package listpositions

import (
	"context"
	"time"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip"
)

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) Handle(ctx context.Context, input *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	id, err := trip.ID(input.GetTripId())
	if err != nil {
		return nil, err
	}

	var from, to time.Time
	if input.From != nil {
		from, err = trip.Time(input.From)
		if err != nil {
			return nil, err
		}
	}
	if input.To != nil {
		to, err = trip.Time(input.To)
		if err != nil {
			return nil, err
		}
	}
	if input.Limit < 0 || (!from.IsZero() && !to.IsZero() && from.After(to)) {
		return nil, trip.Invalid("filter")
	}

	records, err := h.usecase.Execute(ctx, id)
	if err != nil {
		return nil, err
	}

	result := &pb.ListPositionsResponse{Positions: make([]*pb.Position, 0, len(records))}
	for _, record := range records {
		if (!from.IsZero() && record.RecordedAt.Before(from)) || (!to.IsZero() && record.RecordedAt.After(to)) {
			continue
		}
		result.Positions = append(result.Positions, trip.Position(record))
		if input.Limit > 0 && len(result.Positions) == int(input.Limit) {
			break
		}
	}
	return result, nil
}
