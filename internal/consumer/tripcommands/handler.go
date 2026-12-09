package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/SizikovK/TripGo-MVP/internal/model"
)

type command struct {
	CommandID  uuid.UUID    `json:"command_id"`
	UserID     uuid.UUID    `json:"user_id"`
	DriverID   uuid.UUID    `json:"driver_id"`
	StartPoint *coordinates `json:"start_point"`
	EndPoint   *coordinates `json:"end_point"`
	Price      *int64       `json:"price"`
	IssuedAt   time.Time    `json:"issued_at"`
}
type coordinates struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type Handler struct {
	creator      creator
	repository   repository
	transactions transactions
	publisher    publisher
	metrics      metrics
	logger       *slog.Logger
	dlq          string
	timeout      time.Duration
}

func New(creator creator, repository repository, transactions transactions, publisher publisher, metrics metrics, logger *slog.Logger, dlq string, timeout time.Duration) *Handler {
	return &Handler{creator: creator, repository: repository, transactions: transactions, publisher: publisher, metrics: metrics, logger: logger, dlq: dlq, timeout: timeout}
}

func decode(message model.Message) (command, model.CreateTrip, error) {
	var input command
	if err := json.Unmarshal(message.Value, &input); err != nil {
		return input, model.CreateTrip{}, fmt.Errorf("invalid JSON: %w", err)
	}
	if input.CommandID == uuid.Nil || input.IssuedAt.IsZero() || input.Price == nil {
		return input, model.CreateTrip{}, errors.New("missing required command fields")
	}

	start, err := input.StartPoint.value()
	if err != nil {
		return input, model.CreateTrip{}, err
	}
	end, err := input.EndPoint.value()
	if err != nil {
		return input, model.CreateTrip{}, err
	}

	data := model.CreateTrip{
		UserID: input.UserID, DriverID: input.DriverID, Price: *input.Price,
		StartPoint: start, EndPoint: end,
	}
	if string(message.Key) != input.DriverID.String() {
		return input, data, errors.New("message key must equal driver_id")
	}
	return input, data, data.Validate()
}

func (c *coordinates) value() (model.Coordinates, error) {
	if c == nil || c.Latitude == nil || c.Longitude == nil {
		return model.Coordinates{}, errors.New("missing coordinate fields")
	}
	return model.Coordinates{Latitude: *c.Latitude, Longitude: *c.Longitude}, nil
}

func (h *Handler) Handle(ctx context.Context, message model.Message) error {
	input, data, err := decode(message)
	result := "ok"
	if err == nil {
		result, err = h.create(ctx, input.CommandID, data)
	}

	if err != nil {
		if err := h.deadLetter(ctx, message, err); err != nil {
			return err
		}
		result = "dlq"
	}
	h.metrics.Consumed(ctx, result)

	return nil
}

func (h *Handler) create(ctx context.Context, id uuid.UUID, data model.CreateTrip) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	result := "ok"
	err := h.transactions.Do(ctx, func(ctx context.Context) error {
		exists, err := h.repository.CommandProcessed(ctx, id)
		if err != nil {
			return err
		}
		if exists {
			result = "duplicate"
			return nil
		}

		record, err := h.creator.Execute(ctx, data)
		if err != nil {
			return err
		}
		return h.repository.SaveCommand(ctx, id, record.ID)
	})
	return result, err
}

func (h *Handler) deadLetter(ctx context.Context, message model.Message, cause error) error {
	original := message.Topic
	message.Topic = h.dlq
	message.Headers = append(message.Headers,
		model.Header{Key: "dlq.reason", Value: []byte("processing_failed")},
		model.Header{Key: "dlq.error", Value: []byte(cause.Error())},
		model.Header{Key: "dlq.original_topic", Value: []byte(original)},
		model.Header{Key: "dlq.original_partition", Value: []byte(strconv.FormatInt(int64(message.Partition), 10))},
		model.Header{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(message.Offset, 10))},
		model.Header{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
	)
	if err := h.publisher.Publish(ctx, message); err != nil {
		return fmt.Errorf("publish DLQ: %w", err)
	}
	h.logger.ErrorContext(ctx, "command sent to DLQ", "topic", original, "partition", message.Partition, "offset", message.Offset, "error", cause)
	return nil
}
