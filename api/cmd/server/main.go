package main

import (
	"log"

	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/router"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("failed to load config: %v", err)
	}

	e := router.New(cfg)
	if err := e.Start(":" + cfg.Port); err != nil {
		log.Fatalf("failed to start server: %v", err)
	}
}
