package handler

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

func (h *Handler) SpawnInstance(c echo.Context) error {
	userID, err := requireUserID(c)
	if err != nil {
		return err
	}

	instance, err := h.InstanceService.SpawnInstance(c.Request().Context(), c.Param("id"), userID)
	if err != nil {
		return respondServiceError("SpawnInstance", err)
	}
	return c.JSON(http.StatusCreated, instance)
}

func (h *Handler) GetInstance(c echo.Context) error {
	userID, err := requireUserID(c)
	if err != nil {
		return err
	}

	instance, err := h.InstanceService.GetInstance(c.Request().Context(), c.Param("id"), userID)
	if err != nil {
		return respondServiceError("GetInstance", err)
	}
	return c.JSON(http.StatusOK, instance)
}

func (h *Handler) RestartInstance(c echo.Context) error {
	userID, err := requireUserID(c)
	if err != nil {
		return err
	}

	if err := h.InstanceService.RestartInstance(c.Request().Context(), c.Param("id"), userID); err != nil {
		return respondServiceError("RestartInstance", err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h *Handler) DestroyInstance(c echo.Context) error {
	userID, err := requireUserID(c)
	if err != nil {
		return err
	}

	if err := h.InstanceService.DestroyInstance(c.Request().Context(), c.Param("id"), userID); err != nil {
		return respondServiceError("DestroyInstance", err)
	}
	return c.NoContent(http.StatusNoContent)
}

// RegisterInstanceCredentials は ssh/boot2root コンテナの entrypoint から
// X-Internal-Token 付きで呼ばれる内部API。生成済みパスワードを登録する。
func (h *Handler) RegisterInstanceCredentials(c echo.Context) error {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.Password == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "password is required")
	}
	username := req.Username
	if username == "" {
		username = "ctf"
	}

	if err := h.InstanceService.RegisterSSHCredentials(c.Request().Context(), c.Param("id"), username, req.Password); err != nil {
		return respondServiceError("RegisterInstanceCredentials", err)
	}
	return c.NoContent(http.StatusNoContent)
}