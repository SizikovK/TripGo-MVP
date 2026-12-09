package addposition_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/SizikovK/TripGo-MVP/internal/domain/trip"
	pb "github.com/SizikovK/TripGo-MVP/internal/generated/trip/v1"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/trip/addposition"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

func TestHandle(t *testing.T) {
	for _, failure := range []error{nil, &domain.ValidationError{Field: "test", Detail: "invalid"}, domain.ErrTripNotFound, domain.ErrTripCompleted, domain.ErrDriverBusy, errors.New("database failure")} {
		t.Run(errorsLabel(failure), func(t *testing.T) {
			id := uuid.New()
			usecase := NewMockusecase(gomock.NewController(t))
			usecase.EXPECT().Execute(gomock.Any(), gomock.Any(), gomock.Any()).Return(model.Position{TripID: id}, failure)
			response, err := addposition.New(usecase).Handle(context.Background(), &pb.AddPositionRequest{TripId: id.String(), Coordinates: &pb.Coordinates{}, RecordedAt: timestamppb.Now()})
			require.ErrorIs(t, err, failure)
			if failure == nil {
				require.NotNil(t, response)
			} else {
				require.Nil(t, response)
			}
		})
	}
}

func errorsLabel(err error) string {
	if err == nil {
		return "success"
	}
	return err.Error()
}

func TestInvalidInput(t *testing.T) {
	usecase := NewMockusecase(gomock.NewController(t))
	_, err := addposition.New(usecase).Handle(context.Background(), &pb.AddPositionRequest{})
	require.Error(t, err)
}
