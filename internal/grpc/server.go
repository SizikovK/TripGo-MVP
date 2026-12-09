package grpc

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/middleware"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip/addposition"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip/create"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip/finish"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip/get"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip/listpositions"
)

type Dependencies struct {
	Create        *create.Handler
	Get           *get.Handler
	Finish        *finish.Handler
	AddPosition   *addposition.Handler
	ListPositions *listpositions.Handler
	Logger        *slog.Logger
	Traces        trace.TracerProvider
	Meters        metric.MeterProvider
	Timeout       time.Duration
}

type handlers struct {
	pb.UnimplementedTripServiceServer
	dependencies Dependencies
}

func New(dependencies Dependencies) (*grpc.Server, error) {
	interceptor, err := middleware.New(dependencies.Logger, dependencies.Traces, dependencies.Meters, dependencies.Timeout)
	if err != nil {
		return nil, err
	}

	server := grpc.NewServer(grpc.ChainUnaryInterceptor(interceptor, middleware.Recover))
	pb.RegisterTripServiceServer(server, &handlers{dependencies: dependencies})
	check := health.NewServer()
	check.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	check.SetServingStatus(pb.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(server, check)
	reflection.Register(server)
	return server, nil
}

func (h *handlers) CreateTrip(ctx context.Context, input *pb.CreateTripRequest) (*pb.Trip, error) {
	return h.dependencies.Create.Handle(ctx, input)
}

func (h *handlers) GetTrip(ctx context.Context, input *pb.GetTripRequest) (*pb.Trip, error) {
	return h.dependencies.Get.Handle(ctx, input)
}

func (h *handlers) FinishTrip(ctx context.Context, input *pb.FinishTripRequest) (*pb.Trip, error) {
	return h.dependencies.Finish.Handle(ctx, input)
}

func (h *handlers) AddPosition(ctx context.Context, input *pb.AddPositionRequest) (*pb.Position, error) {
	return h.dependencies.AddPosition.Handle(ctx, input)
}

func (h *handlers) ListPositions(ctx context.Context, input *pb.ListPositionsRequest) (*pb.ListPositionsResponse, error) {
	return h.dependencies.ListPositions.Handle(ctx, input)
}
