package main

import (
	"context"
	"log"

	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/router"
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

	e := router.New(cfg, d)
	if err := e.Start(":" + cfg.Port); err != nil {
		log.Fatalf("failed to start server: %v", err)
	}
}
