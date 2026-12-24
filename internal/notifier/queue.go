package notifier

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
)

// Queue is the side of the Redis queue that accepts messages.
type Queue struct {
	redis  *redis.Client
	client *asynq.Client
}

// NewQueue does not connect yet, so it works while Redis is down.
func NewQueue(cfg Config) *Queue {
	opts := cfg.redisOptions()
	// Lets the caller's deadline cut a command short, so that Send answers soon
	// when Redis is gone.
	opts.ContextTimeoutEnabled = true
	rdb := redis.NewClient(opts)
	return &Queue{redis: rdb, client: asynq.NewClientFromRedisClient(rdb)}
}

// calledOffKey marks an event that was called off. That can't be undone, so from
// then on whatever else is still waiting about the event is no longer true.
func calledOffKey(eventID string) string { return "seatkz:called_off:" + eventID }

// Add queues a message under its id. It reports a duplicate if a message with
// that id is already known.
//
// The id is the asynq task id, and asynq refuses a second task with the same id
// for as long as the first one is stored: while it is pending, being sent or
// waiting for a retry; for the retention time once delivered or expired; and in
// the archive once refused.
func (q *Queue) Add(ctx context.Context, req *notifierv1.SendRequest) (duplicate bool, err error) {
	payload, err := proto.Marshal(req)
	if err != nil {
		return false, fmt.Errorf("encode message: %w", err)
	}
	if req.GetEventCancelled() != nil {
		key := calledOffKey(req.GetEvent().GetId())
		if err := q.redis.Set(ctx, key, "", retention).Err(); err != nil {
			return false, fmt.Errorf("mark the event as called off: %w", err)
		}
	}
	_, err = q.client.EnqueueContext(ctx, asynq.NewTask(taskType, payload),
		asynq.TaskID(req.GetId()),
		asynq.Queue(queueName),
		asynq.Retention(retention),
		// Only expiry ends the retries of a failure that may pass. asynq would
		// otherwise archive the message after 25 of them.
		asynq.MaxRetry(math.MaxInt32),
	)
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return true, nil
	}
	return false, err
}

// Ping reports whether Redis can be reached.
func (q *Queue) Ping(ctx context.Context) error { return q.redis.Ping(ctx).Err() }

func (q *Queue) Close() error { return q.redis.Close() }
