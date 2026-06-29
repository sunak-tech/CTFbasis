package handler

import (
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
)

type Handler struct {
    DB  *db.DB
    Cfg *config.Config
}

func New(d *db.DB, cfg *config.Config) *Handler {
    return &Handler{DB: d, Cfg: cfg}
}