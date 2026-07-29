package main

import (
	"context"
	"log"
	"time"

	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/router"
	"github.com/sunak-tech/CTFbasis/api/internal/worker"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	d, err := db.New(context.Background(), cfg)
	if err != nil {
		log.Fatalf("failed to connect to db: %v", err)
	}
	defer d.Pool.Close()

	e, instanceService := router.New(cfg, d)

	cleanupWorker := worker.NewCleanupWorker(instanceService, time.Duration(cfg.CleanupIntervalSeconds)*time.Second)
	go cleanupWorker.Run(context.Background())

	if err := e.Start(":" + cfg.Port); err != nil {
		log.Fatalf("failed to start server: %v", err)
	}
}
