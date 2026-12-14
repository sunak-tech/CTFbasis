package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/sunak-tech/CTFbasis/api/internal/middleware"
	"github.com/sunak-tech/CTFbasis/api/internal/service"
)

// requireUserID は認証済みユーザーIDをcontextから取得する。
// 未認証の場合は401エラーを返す。
func requireUserID(c echo.Context) (string, error) {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return "", echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	return userID, nil
}

// respondServiceError は service 層のエラーを適切な HTTP エラーに変換する。
func respondServiceError(op string, err error) error {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return echo.NewHTTPError(http.StatusRequestEntityTooLarge, "artifact exceeds maximum allowed size")
	}

	switch {
	case errors.Is(err, service.ErrInstanceForbidden), errors.Is(err, service.ErrChallengeForbidden):
		return echo.NewHTTPError(http.StatusForbidden, "forbidden")
	case errors.Is(err, service.ErrInstanceNotFound):
		return echo.NewHTTPError(http.StatusNotFound, "instance not found")
	case errors.Is(err, service.ErrChallengeNotFound):
		return echo.NewHTTPError(http.StatusNotFound, "challenge not found")
	case errors.Is(err, service.ErrRuntimeUnavailable),
		errors.Is(err, service.ErrNoFreeTCPPort),
		errors.Is(err, service.ErrClusterCapacityReached):
		return echo.NewHTTPError(http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, service.ErrChallengeNotReady),
		errors.Is(err, service.ErrChallengeImageNotConfigured),
		errors.Is(err, service.ErrChallengeTypeNotSpawnable),
		errors.Is(err, service.ErrInvalidChallengeInput),
		errors.Is(err, service.ErrInvalidInput):
		return echo.NewHTTPError(http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrChallengeCleanupFailed),
		errors.Is(err, service.ErrInvalidInstanceState):
		return echo.NewHTTPError(http.StatusConflict, err.Error())
	case errors.Is(err, service.ErrMaxInstancesExceeded):
		return echo.NewHTTPError(http.StatusTooManyRequests, err.Error())
	default:
		slog.Error(op+": service error", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "internal error")
	}
}