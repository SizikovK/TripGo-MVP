package events_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SizikovK/TripGo-MVP/internal/gateway/events"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

func TestPublishCompleted(t *testing.T) {
	for _, failure := range []error{nil, errors.New("broker unavailable")} {
		t.Run(resultName(failure), func(t *testing.T) {
			ctrl := gomock.NewController(t)
			publisher := NewMockpublisher(ctrl)
			metrics := NewMockmetrics(ctrl)
			at := time.Now().UTC()
			record := model.Trip{ID: uuid.New(), Data: model.CreateTrip{UserID: uuid.New(), DriverID: uuid.New(), Price: 100}, StartedAt: at, FinishedAt: &at}
			publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, message model.Message) error {
				require.Equal(t, "events", message.Topic)
				require.Equal(t, record.ID.String(), string(message.Key))
				var event events.CompletedEvent
				require.NoError(t, json.Unmarshal(message.Value, &event))
				require.Equal(t, record.ID.String(), event.TripID)
				require.Equal(t, record.UserID.String(), event.UserID)
				require.Equal(t, record.DriverID.String(), event.DriverID)
				require.Equal(t, record.Price, event.Price)
				require.True(t, at.Equal(event.StartedAt))
				require.True(t, at.Equal(*event.FinishedAt))
				require.False(t, event.OccurredAt.IsZero())
				_, err := uuid.Parse(event.EventID)
				require.NoError(t, err)
				require.Equal(t, []model.Header{{Key: "event_type", Value: []byte("trip.completed")}, {Key: "event_id", Value: []byte(event.EventID)}, {Key: "content-type", Value: []byte("application/json")}}, message.Headers)
				return failure
			})
			result := "ok"
			if failure != nil {
				result = "error"
			}
			metrics.EXPECT().Published(gomock.Any(), result)
			require.ErrorIs(t, events.New(publisher, metrics, "events").PublishCompleted(context.Background(), record), failure)
		})
	}
}

func resultName(err error) string {
	if err == nil {
		return "success"
	}
	return "failure"
}
