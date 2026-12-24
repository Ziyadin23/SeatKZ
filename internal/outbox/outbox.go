// Package outbox hands the messages in the notifications table to the notifier, and
// writes the reminders into that table.
//
// A change that a student should hear about writes a row in the same transaction,
// so the message can't get lost between the database and the notifier. Delivery is
// at least once: a row is marked only after the notifier has it, and the notifier
// recognises an id it has seen. Any number of processes may run this at once. See
// docs/PLAN.md, section 5.
package outbox

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials/insecure"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
)

const (
	remindEvery = time.Minute
	relayEvery  = time.Second
	batchSize   = 50
	sendTimeout = 3 * time.Second
	// A batch holds a database connection from the same pool as the requests, so a
	// slow notifier gets this long before the connection is given back.
	batchTime = 5 * time.Second
)

// Outbox runs the two loops.
type Outbox struct {
	pool     *pgxpool.Pool
	notifier notifierv1.NotifierServiceClient
	log      *slog.Logger

	// The constants above. Tests change them.
	remindEvery time.Duration
	relayEvery  time.Duration
	batchSize   int
	sendTimeout time.Duration
	batchTime   time.Duration
}

// New returns an Outbox. Nothing happens until Run.
func New(pool *pgxpool.Pool, notifier notifierv1.NotifierServiceClient, log *slog.Logger) *Outbox {
	return &Outbox{
		pool: pool, notifier: notifier, log: log,
		remindEvery: remindEvery, relayEvery: relayEvery, batchSize: batchSize,
		sendTimeout: sendTimeout, batchTime: batchTime,
	}
}

// Dial prepares the connection to the notifier: plain gRPC, for a private network.
// It doesn't connect yet, so the API starts while the notifier is down.
func Dial(addr string) (*grpc.ClientConn, error) {
	// Two habits of gRPC would hold messages back long after the notifier has returned.
	// Its wait between attempts to connect grows to two minutes. And it looks a name up
	// at most every 30 seconds, while a restarted container can have a new address:
	// "passthrough" leaves the name to the attempt itself, which looks it up each time.
	reconnect := backoff.DefaultConfig
	reconnect.MaxDelay = 5 * time.Second
	return grpc.NewClient("passthrough:///"+addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithConnectParams(grpc.ConnectParams{Backoff: reconnect, MinConnectTimeout: 5 * time.Second}))
}

// Run makes reminders and relays messages until ctx is cancelled, and returns once
// both loops have stopped.
func (o *Outbox) Run(ctx context.Context) {
	var loops sync.WaitGroup
	loops.Go(func() { o.every(ctx, "making reminders", o.remindEvery, o.remind) })
	loops.Go(func() { o.every(ctx, "relaying messages", o.relayEvery, o.relay) })
	loops.Wait()
}

// every runs job now and then once an interval, and again at once while the job
// says there is more to do. Whatever goes wrong is logged and the loop goes on.
func (o *Outbox) every(ctx context.Context, what string, interval time.Duration, job func(context.Context) (bool, error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		more, err := guarded(ctx, job)
		switch {
		case err != nil && ctx.Err() == nil:
			o.log.Error(what+" failed", "error", err)
		case more:
			continue
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// guarded runs job and turns a panic into an error.
func guarded(ctx context.Context, job func(context.Context) (bool, error)) (more bool, err error) {
	defer func() {
		if v := recover(); v != nil {
			more, err = false, fmt.Errorf("panic: %v\n%s", v, debug.Stack())
		}
	}()
	return job(ctx)
}
