package tripcommands_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/SizikovK/TripGo-MVP/internal/consumer/tripcommands"
	"github.com/SizikovK/TripGo-MVP/internal/model"
)

func validMessage(t *testing.T) (model.Message, uuid.UUID, model.CreateTrip) {
	t.Helper()
	id := uuid.New()
	data := model.CreateTrip{UserID: uuid.New(), DriverID: uuid.New(), Price: 100}
	body, err := json.Marshal(map[string]any{"command_id": id, "user_id": data.UserID, "driver_id": data.DriverID, "price": data.Price, "start_point": map[string]float64{"latitude": 0, "longitude": 0}, "end_point": map[string]float64{"latitude": 0, "longitude": 0}, "issued_at": time.Now().UTC()})
	require.NoError(t, err)
	return model.Message{Topic: "commands", Partition: 1, Offset: 10, Key: []byte(data.DriverID.String()), Value: body, Headers: []model.Header{{Key: "content-type", Value: []byte("application/json")}}}, id, data
}

func TestHandle(t *testing.T) {
	failure := errors.New("database failure")
	for _, tc := range []struct {
		name                                 string
		duplicate                            bool
		lookupErr, createErr, saveErr, txErr error
	}{
		{name: "success"}, {name: "duplicate", duplicate: true}, {name: "lookup failure", lookupErr: failure}, {name: "create failure", createErr: failure}, {name: "save failure", saveErr: failure}, {name: "transaction failure", txErr: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			creator := NewMockcreator(ctrl)
			repository := NewMockrepository(ctrl)
			tx := NewMocktransactions(ctrl)
			publisher := NewMockpublisher(ctrl)
			metrics := NewMockmetrics(ctrl)
			message, id, data := validMessage(t)
			if tc.txErr != nil {
				tx.EXPECT().Do(gomock.Any(), gomock.Any()).Return(tc.txErr)
			} else {
				tx.EXPECT().Do(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) })
				repository.EXPECT().CommandProcessed(gomock.Any(), id).Return(tc.duplicate, tc.lookupErr)
				if !tc.duplicate && tc.lookupErr == nil {
					record := model.Trip{ID: uuid.New()}
					creator.EXPECT().Execute(gomock.Any(), data).Return(record, tc.createErr)
					if tc.createErr == nil {
						repository.EXPECT().SaveCommand(gomock.Any(), id, record.ID).Return(tc.saveErr)
					}
				}
			}
			result := "ok"
			if tc.duplicate {
				result = "duplicate"
			}
			if tc.lookupErr != nil || tc.createErr != nil || tc.saveErr != nil || tc.txErr != nil {
				result = "dlq"
				publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, got model.Message) error { checkDLQ(t, message, got); return nil })
			}
			metrics.EXPECT().Consumed(gomock.Any(), result)
			handler := tripcommands.New(creator, repository, tx, publisher, metrics, slog.New(slog.NewTextHandler(io.Discard, nil)), "dlq", time.Second)
			require.NoError(t, handler.Handle(context.Background(), message))
		})
	}
}

func checkDLQ(t *testing.T, original, got model.Message) {
	t.Helper()
	require.Equal(t, "dlq", got.Topic)
	require.Equal(t, original.Value, got.Value)
	require.Equal(t, original.Key, got.Key)
	require.EqualValues(t, len(original.Headers), len(got.Headers)-6)
	for i, header := range original.Headers {
		require.Equal(t, header, got.Headers[i])
	}
	headers := map[string]string{}
	for _, header := range got.Headers {
		headers[header.Key] = string(header.Value)
	}
	for _, key := range []string{"dlq.reason", "dlq.error", "dlq.original_topic", "dlq.original_partition", "dlq.original_offset", "dlq.occurred_at"} {
		require.NotEmpty(t, headers[key])
	}
	require.Equal(t, original.Topic, headers["dlq.original_topic"])
	_, err := time.Parse(time.RFC3339Nano, headers["dlq.occurred_at"])
	require.NoError(t, err)
}

func TestInvalidMessages(t *testing.T) {
	for _, body := range []string{"{", "null", "{}", `{"command_id":"invalid"}`} {
		t.Run(body, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			publisher := NewMockpublisher(ctrl)
			metrics := NewMockmetrics(ctrl)
			message := model.Message{Topic: "commands", Value: []byte(body)}
			publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, got model.Message) error { checkDLQ(t, message, got); return nil })
			metrics.EXPECT().Consumed(gomock.Any(), "dlq")
			handler := tripcommands.New(NewMockcreator(ctrl), NewMockrepository(ctrl), NewMocktransactions(ctrl), publisher, metrics, slog.New(slog.NewTextHandler(io.Discard, nil)), "dlq", time.Second)
			require.NoError(t, handler.Handle(context.Background(), message))
		})
	}
}

func TestDLQFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	publisher := NewMockpublisher(ctrl)
	failure := errors.New("broker unavailable")
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(failure)
	handler := tripcommands.New(NewMockcreator(ctrl), NewMockrepository(ctrl), NewMocktransactions(ctrl), publisher, NewMockmetrics(ctrl), slog.New(slog.NewTextHandler(io.Discard, nil)), "dlq", time.Second)
	require.ErrorIs(t, handler.Handle(context.Background(), model.Message{Value: []byte("bad")}), failure)
}
