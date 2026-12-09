package trip_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/SizikovK/TripGo-MVP/internal/domain/trip"
	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

func TestConversions(t *testing.T) {
	_, err := trip.Create(nil)
	require.Error(t, err)
	_, err = trip.Coordinates(nil)
	require.Error(t, err)
	for _, value := range []*timestamppb.Timestamp{nil, {Seconds: 253402300800}} {
		_, err := trip.Time(value)
		require.Error(t, err)
	}
	at := time.Now().UTC()
	got, err := trip.Time(timestamppb.New(at))
	require.NoError(t, err)
	require.True(t, at.Equal(got))
	zero, err := trip.Time(timestamppb.New(time.Time{}))
	require.NoError(t, err)
	require.True(t, zero.IsZero())

	source := &pb.CreateTripRequest{UserId: uuid.NewString(), DriverId: uuid.NewString(), StartPoint: &pb.Coordinates{Latitude: 1, Longitude: 2}, EndPoint: &pb.Coordinates{Latitude: 3, Longitude: 4}, Price: 100}
	data, err := trip.Create(source)
	require.NoError(t, err)
	record := model.Trip{Data: data, ID: uuid.New(), Status: domain.StatusCompleted, StartedAt: at, FinishedAt: &at, LastPositionAt: &at}
	result := trip.Trip(record)
	require.Equal(t, source.UserId, result.UserId)
	require.Equal(t, source.StartPoint, result.StartPoint)
	require.Equal(t, source.EndPoint, result.EndPoint)
	require.Equal(t, source.Price, result.Price)
	require.Equal(t, pb.TripStatus_TRIP_STATUS_COMPLETED, result.Status)
	require.True(t, at.Equal(result.StartedAt.AsTime()))
	require.True(t, at.Equal(result.FinishedAt.AsTime()))
	require.True(t, at.Equal(result.LastPositionAt.AsTime()))
	require.Nil(t, trip.Trip(model.Trip{}).StartedAt)
	require.Nil(t, trip.Trip(model.Trip{}).FinishedAt)
	require.Nil(t, trip.Trip(model.Trip{}).LastPositionAt)
	point := trip.Position(model.Position{TripID: record.ID, ID: 5, PositionData: model.PositionData{Coordinates: model.Coordinates{Latitude: 1, Longitude: 2}, RecordedAt: at}})
	require.Equal(t, int64(5), point.Id)
	require.Equal(t, record.ID.String(), point.TripId)
	require.True(t, at.Equal(point.RecordedAt.AsTime()))
}
