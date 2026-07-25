package main

import (
	"context"
	"log"

	"github.com/trogers1052/trading-go-commons/env"
	"github.com/trogers1052/trading-go-commons/httpserver"

	"github.com/trogers1052/break-glass/internal/config"
	"github.com/trogers1052/break-glass/internal/service"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	// Health endpoint (liveness/readiness probe target).
	healthPort := env.String("HEALTH_PORT", "8080")
	healthServer := httpserver.NewHealthServer(":" + healthPort)
	healthErrCh := healthServer.Start()
	go func() {
		if err := <-healthErrCh; err != nil {
			log.Printf("Health server error: %v", err)
		}
	}()
	log.Printf("Health endpoint: http://localhost:%s/health", healthPort)

	// Load configuration.
	cfg := config.Load()

	// Create the break-glass service.
	svc := service.New(cfg)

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

	// Wait for shutdown signal (or service error).
	<-ctx.Done()
	log.Printf("Shutting down")

	cancel()
	if err := healthServer.Shutdown(context.Background()); err != nil {
		log.Printf("Health server shutdown error: %v", err)
	}
	svc.Stop()
}
