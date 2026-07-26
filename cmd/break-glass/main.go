package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/trogers1052/trading-go-commons/env"
	"github.com/trogers1052/trading-go-commons/httpserver"

	"github.com/trogers1052/break-glass/internal/alert"
	"github.com/trogers1052/break-glass/internal/config"
	"github.com/trogers1052/break-glass/internal/health"
	"github.com/trogers1052/break-glass/internal/selfheal"
	"github.com/trogers1052/break-glass/internal/service"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	// Liveness probe: the scheduler loop beats it every 30s, so /health returns
	// 503 (not a false 200) if that loop dies or hangs.
	probe := health.NewProbe(90 * time.Second)

	healthPort := env.String("HEALTH_PORT", "8080")
	healthServer := health.NewServer(":"+healthPort, probe)
	healthErrCh := healthServer.Start()
	go func() {
		if err := <-healthErrCh; err != nil {
			log.Printf("Health server error: %v", err)
		}
	}()
	log.Printf("Health endpoint (liveness): http://localhost:%s/health", healthPort)

	// Load configuration.
	cfg := config.Load()

	// Create the break-glass service.
	svc := service.New(cfg, probe)

	// Context cancelled on SIGINT/SIGTERM.
	signalCtx, stop := httpserver.SignalContext()
	defer stop()

	// Derive a cancellable context so a service error can also trigger shutdown.
	ctx, cancel := context.WithCancel(signalCtx)
	defer cancel()

	if err := svc.Initialize(ctx); err != nil {
		log.Fatalf("Failed to initialize service: %v", err)
	}

	go func() {
		if err := svc.Start(ctx); err != nil {
			log.Printf("Service error: %v", err)
			cancel()
		}
	}()

	// Self-heal: page + exit(1) if the scheduler heartbeat goes stale, so
	// `restart: unless-stopped` recovers a wedged loop. Uses its own Redis client
	// (a churn counter that survives restarts) and its own alert emitter so a
	// degraded service can still page.
	if cfg.SelfHealEnabled {
		healRedis := redis.NewClient(&redis.Options{
			Addr:     fmt.Sprintf("%s:%d", cfg.RedisHost, cfg.RedisPort),
			Password: cfg.RedisPassword,
			DB:       cfg.RedisDB,
		})
		guard := selfheal.New(selfheal.Options{
			Name:       "break-glass",
			Probe:      probe,
			Check:      time.Duration(cfg.SelfHealCheckSeconds) * time.Second,
			ChurnLimit: cfg.SelfHealChurnLimit,
			Emit:       alert.New(cfg.TelegramBotToken, cfg.TelegramChatID).EmitText,
			Churn: selfheal.NewRedisChurn(healRedis, cfg.SelfHealChurnKey,
				time.Duration(cfg.SelfHealChurnMinutes)*time.Minute),
		})
		go guard.Run(ctx)
	}

	// Wait for shutdown signal (or service error).
	<-ctx.Done()
	log.Printf("Shutting down")

	cancel()
	if err := healthServer.Shutdown(context.Background()); err != nil {
		log.Printf("Health server shutdown error: %v", err)
	}
	svc.Stop()
}
