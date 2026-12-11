package worker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/sunak-tech/CTFbasis/api/internal/service"
)

const defaultOrphanNamespaceGracePeriod = 5 * time.Minute

// CleanupWorker は TTL を過ぎたインスタンスを定期的に破棄する
// バックグラウンドワーカー。
type CleanupWorker struct {
	instanceService *service.InstanceService
	interval        time.Duration
}

func NewCleanupWorker(instanceService *service.InstanceService, interval time.Duration) *CleanupWorker {
	return &CleanupWorker{instanceService: instanceService, interval: interval}
}

// Run は ctx がキャンセルされるまで interval ごとに掃除を実行し続ける。
func (w *CleanupWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runOnce(ctx)
		}
	}
}

func (w *CleanupWorker) runOnce(ctx context.Context) {
	destroyed, err := w.instanceService.DestroyExpiredInstances(ctx)
	if err != nil {
		slog.Error("cleanup worker: destroy expired instances", "err", err)
	}
	if destroyed > 0 {
		slog.Info("cleanup worker: destroyed expired instances", "count", destroyed)
	}

	cleaned, err := w.instanceService.CleanupOrphanNamespaces(ctx, defaultOrphanNamespaceGracePeriod)
	if err != nil && !errors.Is(err, service.ErrRuntimeUnavailable) {
		slog.Error("cleanup worker: cleanup orphan namespaces", "err", err)
	}
	if cleaned > 0 {
		slog.Info("cleanup worker: cleaned orphan namespaces", "count", cleaned)
	}
}
