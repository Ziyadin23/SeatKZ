package notifier

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
	"github.com/Ziyadin23/SeatKZ/internal/telegram"
)

// How long Send may wait for Redis before answering UNAVAILABLE.
const enqueueTimeout = 2 * time.Second

// Server implements the gRPC service.
type Server struct {
	notifierv1.UnimplementedNotifierServiceServer
	queue *Queue
	log   *slog.Logger
}

func NewServer(queue *Queue, log *slog.Logger) *Server {
	return &Server{queue: queue, log: log}
}

func (s *Server) Send(ctx context.Context, req *notifierv1.SendRequest) (*notifierv1.SendResponse, error) {
	start := time.Now()
	log := s.log.With("id", req.GetId(), "kind", kindOf(req))

	if err := validate(req); err != nil {
		log.Warn("message rejected", "outcome", "invalid", "error", err.Error())
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx, cancel := context.WithTimeout(ctx, enqueueTimeout)
	defer cancel()
	duplicate, err := s.queue.Add(ctx, req)
	if err != nil {
		log.Error("message not queued", "outcome", "unavailable", "error", err.Error(), "duration", time.Since(start))
		return nil, status.Error(codes.Unavailable, "the message queue can't be reached, try again later")
	}

	outcome := "queued"
	if duplicate {
		outcome = "duplicate"
	}
	log.Info("message accepted", "outcome", outcome, "duration", time.Since(start))
	return &notifierv1.SendResponse{Duplicate: duplicate}, nil
}

// validate rejects what could never be delivered, however often it is retried.
func validate(req *notifierv1.SendRequest) error {
	event := req.GetEvent()
	switch {
	case strings.TrimSpace(req.GetId()) == "":
		return errors.New("id is missing")
	case req.GetChatId() <= 0:
		return errors.New("chat_id must be positive")
	case req.GetExpiresAt() == nil:
		return errors.New("expires_at is missing")
	case req.GetExpiresAt().CheckValid() != nil:
		return errors.New("expires_at is not a valid time")
	case req.GetMessage() == nil:
		return errors.New("message is missing")
	case event == nil:
		return errors.New("event is missing")
	case event.GetId() == "":
		return errors.New("event.id is missing")
	case event.GetTitle() == "":
		return errors.New("event.title is missing")
	case event.GetStartsAt() == nil || event.GetStartsAt().CheckValid() != nil:
		return errors.New("event.starts_at is missing or not a valid time")
	}

	var ticket string
	switch m := req.GetMessage().(type) {
	case *notifierv1.SendRequest_SeatPromoted:
		ticket = m.SeatPromoted.GetTicketCode()
	case *notifierv1.SendRequest_EventReminder:
		ticket = m.EventReminder.GetTicketCode()
	default:
		return nil
	}
	switch {
	case ticket == "":
		return errors.New("ticket_code is missing")
	case len(ticket) > 256:
		return errors.New("ticket_code is too long")
	}
	// The button under the ticket carries the event id.
	if _, err := telegram.ButtonData(telegram.ActionCancel, event.GetId()); err != nil {
		return errors.New("event.id must be a UUID")
	}
	return nil
}

// kindOf names the message the way the notifications table does.
func kindOf(req *notifierv1.SendRequest) string {
	switch req.GetMessage().(type) {
	case *notifierv1.SendRequest_SeatPromoted:
		return "seat_promoted"
	case *notifierv1.SendRequest_EventReminder:
		return "event_reminder"
	case *notifierv1.SendRequest_EventChanged:
		return "event_changed"
	case *notifierv1.SendRequest_EventCancelled:
		return "event_cancelled"
	}
	return "unknown"
}
