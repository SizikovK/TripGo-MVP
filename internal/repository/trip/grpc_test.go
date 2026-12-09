//go:build integration

package trip_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	api "github.com/SizikovK/TripGo-MVP/internal/generated"
	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	grpcserver "github.com/SizikovK/TripGo-MVP/internal/grpc"
	grpcadd "github.com/SizikovK/TripGo-MVP/internal/grpc/trip/addposition"
	grpccreate "github.com/SizikovK/TripGo-MVP/internal/grpc/trip/create"
	grpcfinish "github.com/SizikovK/TripGo-MVP/internal/grpc/trip/finish"
	grpcget "github.com/SizikovK/TripGo-MVP/internal/grpc/trip/get"
	grpclist "github.com/SizikovK/TripGo-MVP/internal/grpc/trip/listpositions"
	httpget "github.com/SizikovK/TripGo-MVP/internal/http/trip/get"
	"github.com/SizikovK/TripGo-MVP/internal/infra/clock"
	"github.com/SizikovK/TripGo-MVP/internal/infra/postgres/transaction"
	"github.com/SizikovK/TripGo-MVP/internal/infra/telemetry"
	"github.com/SizikovK/TripGo-MVP/internal/repository/trip"
	positioncreate "github.com/SizikovK/TripGo-MVP/internal/usecase/position/create"
	positionlist "github.com/SizikovK/TripGo-MVP/internal/usecase/position/list"
	"github.com/SizikovK/TripGo-MVP/internal/usecase/trip/create"
	"github.com/SizikovK/TripGo-MVP/internal/usecase/trip/finish"
	"github.com/SizikovK/TripGo-MVP/internal/usecase/trip/get"
)

type positionCanceller struct{}

func (positionCanceller) Cancel(uuid.UUID) {}

func TestGRPCAndHTTP(t *testing.T) {
	ctx, pool := testPool(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	meters := noop.NewMeterProvider()
	repository := trip.New(pool)
	tx := transaction.New(pool, time.Second)
	metrics, err := telemetry.NewTrips(meters.Meter("test"), repository.CountActive, time.Second, logger)
	require.NoError(t, err)
	positions, err := telemetry.NewPositions(meters.Meter("positions"))
	require.NoError(t, err)
	createTrip := create.New(repository, tx, logger, metrics)
	getTrip := get.New(repository)
	finishTrip := finish.New(repository, tx, logger, metrics, discardEvents{})
	addPosition := positioncreate.New(repository, tx, positionCanceller{}, clock.Clock{}, positions, logger)
	listPositions := positionlist.New(repository)
	server, err := grpcserver.New(grpcserver.Dependencies{Create: grpccreate.New(createTrip), Get: grpcget.New(getTrip), Finish: grpcfinish.New(finishTrip), AddPosition: grpcadd.New(addPosition), ListPositions: grpclist.New(listPositions), Logger: logger, Traces: tracenoop.NewTracerProvider(), Meters: meters, Timeout: 5 * time.Second})
	require.NoError(t, err)
	listener := bufconn.Listen(1 << 20)
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	t.Cleanup(func() { server.GracefulStop(); require.NoError(t, <-stopped) })
	connection, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connection.Close()) })
	client := pb.NewTripServiceClient(connection)
	check, err := healthpb.NewHealthClient(connection).Check(ctx, &healthpb.HealthCheckRequest{Service: pb.TripService_ServiceDesc.ServiceName})
	require.NoError(t, err)
	require.Equal(t, healthpb.HealthCheckResponse_SERVING, check.Status)
	require.Contains(t, server.GetServiceInfo(), "grpc.reflection.v1.ServerReflection")

	request := &pb.CreateTripRequest{UserId: uuid.NewString(), DriverId: uuid.NewString(), StartPoint: &pb.Coordinates{Latitude: 1, Longitude: 2}, EndPoint: &pb.Coordinates{Latitude: 3, Longitude: 4}, Price: 100}
	record, err := client.CreateTrip(ctx, request)
	require.NoError(t, err)
	_, err = client.CreateTrip(ctx, request)
	require.Equal(t, codes.AlreadyExists, status.Code(err))
	actual, err := client.GetTrip(ctx, &pb.GetTripRequest{TripId: record.Id})
	require.NoError(t, err)
	require.Equal(t, record.Id, actual.Id)
	require.Equal(t, record.Price, actual.Price)
	record = actual
	_, err = client.GetTrip(ctx, &pb.GetTripRequest{TripId: "bad"})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.GetTrip(ctx, &pb.GetTripRequest{TripId: uuid.NewString()})
	require.Equal(t, codes.NotFound, status.Code(err))

	response := httptest.NewRecorder()
	httpget.New(getTrip, logger, time.Second).Handle(response, httptest.NewRequest("GET", "/", nil), uuid.MustParse(record.Id))
	require.Equal(t, 200, response.Code)
	var httpTrip api.Trip
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &httpTrip))
	require.Equal(t, record.Id, httpTrip.Id.String())
	require.Equal(t, record.UserId, httpTrip.UserId.String())
	require.Equal(t, record.DriverId, httpTrip.DriverId.String())
	require.Equal(t, record.Price, httpTrip.Price)
	require.Equal(t, record.StartPoint.Latitude, httpTrip.StartPoint.Latitude)
	require.True(t, record.StartedAt.AsTime().Equal(httpTrip.StartedAt))

	route, err := client.ListPositions(ctx, &pb.ListPositionsRequest{TripId: record.Id})
	require.NoError(t, err)
	require.Empty(t, route.Positions)
	pointRequest := &pb.AddPositionRequest{TripId: record.Id, Coordinates: &pb.Coordinates{Latitude: 5, Longitude: 6}, RecordedAt: timestamppb.New(time.Now().UTC().Truncate(time.Microsecond))}
	point, err := client.AddPosition(ctx, pointRequest)
	require.NoError(t, err)
	route, err = client.ListPositions(ctx, &pb.ListPositionsRequest{TripId: record.Id, Limit: 1})
	require.NoError(t, err)
	require.Len(t, route.Positions, 1)
	require.True(t, proto.Equal(point, route.Positions[0]))
	record, err = client.FinishTrip(ctx, &pb.FinishTripRequest{TripId: record.Id})
	require.NoError(t, err)
	require.Equal(t, pb.TripStatus_TRIP_STATUS_COMPLETED, record.Status)
	_, err = client.FinishTrip(ctx, &pb.FinishTripRequest{TripId: record.Id})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	_, err = client.AddPosition(ctx, pointRequest)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
}
