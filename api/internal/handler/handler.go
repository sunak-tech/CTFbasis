package handler

import (
	"github.com/google/uuid"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/service"
)

type Handler struct {
	DB               *db.DB
	Cfg              *config.Config
	ChallengeService *service.ChallengeService
	InstanceService  *service.InstanceService
	NonceStore       auth.NonceStore
}

func New(d *db.DB, cfg *config.Config, cs *service.ChallengeService, is *service.InstanceService, ns auth.NonceStore) *Handler {
	return &Handler{DB: d, Cfg: cfg, ChallengeService: cs, InstanceService: is, NonceStore: ns}
}

func parseUUID(s string) (uuid.UUID, error) {
	return uuid.Parse(s)
}