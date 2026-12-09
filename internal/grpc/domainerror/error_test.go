package domainerror_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/SizikovK/TripGo-MVP/internal/domain/trip"
	"github.com/SizikovK/TripGo-MVP/internal/grpc/domainerror"
)

func TestFrom(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code codes.Code
	}{
		{nil, codes.OK},
		{&trip.ValidationError{Field: "price", Detail: "invalid"}, codes.InvalidArgument},
		{trip.ErrTripNotFound, codes.NotFound},
		{trip.ErrTripCompleted, codes.FailedPrecondition},
		{trip.ErrDriverBusy, codes.AlreadyExists},
		{errors.New("database secret"), codes.Internal},
	} {
		result := domainerror.From(tc.err)
		require.Equal(t, tc.code, status.Code(result))
		if tc.code == codes.Internal {
			require.NotContains(t, result.Error(), "secret")
		}
	}
}
