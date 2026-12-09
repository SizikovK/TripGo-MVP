package trip

import (
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/SizikovK/TripGo-MVP/internal/domain/trip"
	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

func Invalid(field string) error {
	return &domain.ValidationError{Field: field, Detail: "required or invalid"}
}

func ID(value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, Invalid("trip_id")
	}
	return id, nil
}

func Coordinates(value *pb.Coordinates) (model.Coordinates, error) {
	if value == nil {
		return model.Coordinates{}, Invalid("coordinates")
	}
	return model.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude}, nil
}

func Time(value *timestamppb.Timestamp) (time.Time, error) {
	if value == nil || value.CheckValid() != nil {
		return time.Time{}, Invalid("timestamp")
	}
	return value.AsTime(), nil
}

func timestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value)
}

func optionalTime(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return timestamp(*value)
}

func Trip(value model.Trip) *pb.Trip {
	status := pb.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch value.Status {
	case domain.StatusActive:
		status = pb.TripStatus_TRIP_STATUS_ACTIVE
	case domain.StatusCompleted:
		status = pb.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &pb.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		StartPoint: &pb.Coordinates{Latitude: value.StartPoint.Latitude, Longitude: value.StartPoint.Longitude},
		EndPoint:   &pb.Coordinates{Latitude: value.EndPoint.Latitude, Longitude: value.EndPoint.Longitude},
		Price:      value.Price, Status: status, StartedAt: timestamp(value.StartedAt),
		FinishedAt: optionalTime(value.FinishedAt), LastPositionAt: optionalTime(value.LastPositionAt),
	}
}

func Position(value model.Position) *pb.Position {
	return &pb.Position{Id: value.ID, TripId: value.TripID.String(), Coordinates: &pb.Coordinates{Latitude: value.Coordinates.Latitude, Longitude: value.Coordinates.Longitude}, RecordedAt: timestamp(value.RecordedAt)}
}

func Create(value *pb.CreateTripRequest) (model.CreateTrip, error) {
	if value == nil {
		return model.CreateTrip{}, Invalid("request")
	}
	userID, err := uuid.Parse(value.UserId)
	if err != nil {
		return model.CreateTrip{}, Invalid("user_id")
	}
	driverID, err := uuid.Parse(value.DriverId)
	if err != nil {
		return model.CreateTrip{}, Invalid("driver_id")
	}
	start, err := Coordinates(value.StartPoint)
	if err != nil {
		return model.CreateTrip{}, err
	}
	end, err := Coordinates(value.EndPoint)
	if err != nil {
		return model.CreateTrip{}, err
	}
	return model.CreateTrip{UserID: userID, DriverID: driverID, StartPoint: start, EndPoint: end, Price: value.Price}, nil
}
