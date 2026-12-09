package push

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/push/v1"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

func TestRequestPosition(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			client := NewMockclient(gomock.NewController(t))
			duration, err := noop.NewMeterProvider().Meter("test").Float64Histogram("duration")
			require.NoError(t, err)
			gateway := &Gateway{client: client, timeout: time.Second, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), traces: tracenoop.NewTracerProvider(), duration: duration}
			request := model.PositionRequest{TripID: uuid.New(), DriverID: uuid.New()}
			client.EXPECT().SendPush(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, data *pb.SendPushRequest, _ ...grpc.CallOption) (*pb.SendPushResponse, error) {
				_, ok := ctx.Deadline()
				require.True(t, ok)
				require.Equal(t, request.DriverID.String(), data.RecipientId)
				require.Equal(t, request.TripID.String(), data.Data["trip_id"])
				require.Equal(t, pb.PushKind_PUSH_KIND_REQUEST_POSITION, data.Kind)
				_, err := uuid.Parse(data.RequestId)
				require.NoError(t, err)
				return &pb.SendPushResponse{}, status.Error(code, "failure")
			})
			err = gateway.RequestPosition(context.Background(), request)
			require.Equal(t, code, status.Code(err))
		})
	}
}
