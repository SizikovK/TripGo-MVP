package events

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type CompletedEvent struct {
	EventID    string     `json:"event_id"`
	EventType  string     `json:"event_type"`
	TripID     string     `json:"trip_id"`
	UserID     string     `json:"user_id"`
	DriverID   string     `json:"driver_id"`
	Price      int64      `json:"price"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	OccurredAt time.Time  `json:"occurred_at"`
}

type Gateway struct {
	publisher publisher
	metrics   metrics
	topic     string
}

func New(publisher publisher, metrics metrics, topic string) *Gateway {
	return &Gateway{publisher: publisher, metrics: metrics, topic: topic}
}

func (g *Gateway) PublishCompleted(ctx context.Context, record model.Trip) error {
	event := CompletedEvent{
		EventID: uuid.NewString(), EventType: "trip.completed", TripID: record.ID.String(),
		UserID: record.UserID.String(), DriverID: record.DriverID.String(), Price: record.Price,
		StartedAt: record.StartedAt, FinishedAt: record.FinishedAt, OccurredAt: time.Now().UTC(),
	}
	body, err := json.Marshal(event)
	if err == nil {
		err = g.publisher.Publish(ctx, model.Message{Topic: g.topic, Key: []byte(event.TripID), Value: body, Headers: []model.Header{
			{Key: "event_type", Value: []byte(event.EventType)}, {Key: "event_id", Value: []byte(event.EventID)}, {Key: "content-type", Value: []byte("application/json")},
		}})
	}

	result := "ok"
	if err != nil {
		result = "error"
	}

	g.metrics.Published(ctx, result)
	if err != nil {
		return fmt.Errorf("publish trip completed: %w", err)
	}

	return nil
}
