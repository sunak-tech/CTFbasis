package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
)

// ListAdminInstances は全ユーザー分の instances を無条件・無フィルタで返す
// (GET /api/admin/instances, admin ロールのみ)。
func (h *Handler) ListAdminInstances(c echo.Context) error {
	instances, err := h.DB.Queries.ListAllInstances(c.Request().Context())
	if err != nil {
		return respondServiceError("ListAdminInstances", err)
	}
	return c.JSON(http.StatusOK, instances)
}

// DeleteAdminInstance は管理者が所有者を問わず任意インスタンスを強制破棄する
// (DELETE /api/admin/instances/:id, admin ロールのみ)。
func (h *Handler) DeleteAdminInstance(c echo.Context) error {
	if err := h.InstanceService.ForceDestroyInstance(c.Request().Context(), c.Param("id")); err != nil {
		return respondServiceError("DeleteAdminInstance", err)
	}
	return c.NoContent(http.StatusNoContent)
}

// adminUserView は ListAdminUsers のレスポンス。hashed_password は含めない。
type adminUserView struct {
	ID        uuid.UUID `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

// ListAdminUsers は全ユーザー一覧を返す (GET /api/admin/users, admin ロールのみ)。
// hashed_password は絶対にレスポンスへ含めない。
func (h *Handler) ListAdminUsers(c echo.Context) error {
	users, err := h.DB.Queries.ListUsers(c.Request().Context())
	if err != nil {
		return respondServiceError("ListAdminUsers", err)
	}

	views := make([]adminUserView, 0, len(users))
	for _, u := range users {
		views = append(views, adminUserView{
			ID:        u.ID,
			Username:  u.Username,
			Role:      u.Role,
			CreatedAt: u.CreatedAt,
		})
	}
	return c.JSON(http.StatusOK, views)
}

type updateUserRoleRequest struct {
	Role string `json:"role" validate:"required"`
}

// UpdateUserRoleAdmin godoc
// PATCH /api/admin/users/:id/role (admin ロールのみ)
// player/author/admin 以外の role は 400。author アカウントは自己登録できない
// ため、このAPIでの昇格が唯一の作成経路になる。
func (h *Handler) UpdateUserRoleAdmin(c echo.Context) error {
	id, err := parseUUID(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid user id")
	}

	var req updateUserRoleRequest
	if err := c.Bind(&req); err != nil {
		return echo.ErrBadRequest
	}
	switch req.Role {
	case "player", "author", "admin":
	default:
		return echo.NewHTTPError(http.StatusBadRequest, "role must be one of player, author, admin")
	}

	user, err := h.DB.Queries.UpdateUserRole(c.Request().Context(), sqlc.UpdateUserRoleParams{
		ID:   id,
		Role: req.Role,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return echo.NewHTTPError(http.StatusNotFound, "user not found")
		}
		return respondServiceError("UpdateUserRoleAdmin", err)
	}

	return c.JSON(http.StatusOK, adminUserView{
		ID:        user.ID,
		Username:  user.Username,
		Role:      user.Role,
		CreatedAt: user.CreatedAt,
	})
}

type cleanupResponse struct {
	Destroyed int    `json:"destroyed"`
	Errors    string `json:"errors,omitempty"`
}

// CleanupAdminInstances は TTL 切れインスタンスの手動一括削除
// (POST /api/admin/cleanup, admin ロールのみ)。cleanup worker が定期実行
// しているのと同じ InstanceService.DestroyExpiredInstances をそのまま呼ぶ。
func (h *Handler) CleanupAdminInstances(c echo.Context) error {
	destroyed, err := h.InstanceService.DestroyExpiredInstances(c.Request().Context())
	resp := cleanupResponse{Destroyed: destroyed}
	if err != nil {
		resp.Errors = err.Error()
	}
	return c.JSON(http.StatusOK, resp)
}

type adminStatsResponse struct {
	TotalUsers          int64            `json:"total_users"`
	ChallengesPublished int64            `json:"challenges_published"`
	ChallengesDraft     int64            `json:"challenges_draft"`
	RunningInstances    int64            `json:"running_instances"`
	InstancesByType     map[string]int64 `json:"instances_by_type"`
}

// AdminStats はユーザー数・challenge数(公開/下書き別)・稼働中instance数・
// type別instance数を返す (GET /api/admin/stats, admin ロールのみ)。
func (h *Handler) AdminStats(c echo.Context) error {
	ctx := c.Request().Context()

	totalUsers, err := h.DB.Queries.CountUsers(ctx)
	if err != nil {
		return respondServiceError("AdminStats", err)
	}

	byPublished, err := h.DB.Queries.CountChallengesByPublished(ctx)
	if err != nil {
		return respondServiceError("AdminStats", err)
	}
	var published, draft int64
	for _, row := range byPublished {
		if row.Published {
			published = row.Count
		} else {
			draft = row.Count
		}
	}

	running, err := h.DB.Queries.CountRunningInstances(ctx)
	if err != nil {
		return respondServiceError("AdminStats", err)
	}

	byType, err := h.DB.Queries.CountInstancesByChallengeType(ctx)
	if err != nil {
		return respondServiceError("AdminStats", err)
	}
	instancesByType := make(map[string]int64, len(byType))
	for _, row := range byType {
		instancesByType[row.ChallengeType] = row.Count
	}

	return c.JSON(http.StatusOK, adminStatsResponse{
		TotalUsers:          totalUsers,
		ChallengesPublished: published,
		ChallengesDraft:     draft,
		RunningInstances:    running,
		InstancesByType:     instancesByType,
	})
}
