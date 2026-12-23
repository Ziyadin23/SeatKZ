package notifier

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	notifierv1 "github.com/Ziyadin23/SeatKZ/internal/gen/seatkz/notifier/v1"
)

// How long calls still open may take to finish once the service is stopping.
const drainTimeout = 5 * time.Second

// Run serves gRPC on lis and delivers queued messages until ctx is cancelled.
// Then it stops taking calls, finishes the messages being sent and returns.
// What is still queued stays in Redis for the next start.
func Run(ctx context.Context, lis net.Listener, cfg Config) error {
	cfg = cfg.withDefaults()

	queue := NewQueue(cfg)
	defer func() { _ = queue.Close() }()

	worker := NewWorker(cfg)
	if err := worker.Start(); err != nil {
		return fmt.Errorf("start worker: %w", err)
	}

	server := grpc.NewServer()
	notifierv1.RegisterNotifierServiceServer(server, NewServer(queue, cfg.Logger))
	checks := health.NewServer()
	healthpb.RegisterHealthServer(server, checks)

	watchCtx, stopWatching := context.WithCancel(ctx)
	var watching sync.WaitGroup
	check := healthChecker(checks, queue, cfg.Logger)
	check(watchCtx) // so the first answer is already right
	watching.Go(func() {
		ticker := time.NewTicker(cfg.HealthInterval)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				check(watchCtx)
			}
		}
	})

	served := make(chan error, 1)
	go func() { served <- server.Serve(lis) }()
	cfg.Logger.Info("notifier listening", "addr", lis.Addr().String())

	var err error
	select {
	case <-ctx.Done():
	case err = <-served:
		err = fmt.Errorf("serve: %w", err)
	}

	cfg.Logger.Info("notifier stopping")
	stopWatching()
	watching.Wait()
	checks.Shutdown() // NOT_SERVING from here on

	closed := make(chan struct{})
	go func() {
		server.GracefulStop()
		close(closed)
	}()
	worker.Stop()
	select {
	case <-closed:
	case <-time.After(drainTimeout):
		// A health watch never ends by itself.
		server.Stop()
		<-closed
	}
	cfg.Logger.Info("notifier stopped")
	return err
}

// healthChecker returns a function that reports SERVING while Redis answers,
// since without it no message can be accepted.
func healthChecker(checks *health.Server, queue *Queue, log *slog.Logger) func(context.Context) {
	last := healthpb.HealthCheckResponse_UNKNOWN
	return func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		err := queue.Ping(ctx)
		if errors.Is(ctx.Err(), context.Canceled) {
			return // stopping, which says nothing about Redis
		}
		now := healthpb.HealthCheckResponse_SERVING
		if err != nil {
			now = healthpb.HealthCheckResponse_NOT_SERVING
		}
		checks.SetServingStatus("", now)
		checks.SetServingStatus(notifierv1.NotifierService_ServiceDesc.ServiceName, now)
		if now == last {
			return
		}
		last = now
		if err != nil {
			log.Warn("Redis is unreachable", "status", now.String(), "error", err.Error())
		} else {
			log.Info("Redis is reachable", "status", now.String())
		}
	}
}
