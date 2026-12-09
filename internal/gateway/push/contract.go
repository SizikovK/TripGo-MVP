//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package push

package push

import (
	"context"

	"google.golang.org/grpc"

	pb "github.com/SizikovK/TripGo-MVP/internal/generated/push/v1"
)

type client interface {
	SendPush(context.Context, *pb.SendPushRequest, ...grpc.CallOption) (*pb.SendPushResponse, error)
}
