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