package handler

import (
	"log/slog"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/sunak-tech/CTFbasis/api/internal/middleware"
	"github.com/sunak-tech/CTFbasis/api/internal/service"
)

func (h *Handler) ListChallenges(c echo.Context) error {
	challenges, err := h.DB.Queries.ListPublishedChallenges(c.Request().Context())
	if err != nil {
		slog.Error("ListChallenges: db error", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list challenges")
	}
	return c.JSON(http.StatusOK, challenges)
}

func (h *Handler) GetChallenge(c echo.Context) error {
	id := c.Param("id")
	role, _ := c.Get(middleware.CtxRole).(string)
	userID, _ := c.Get(middleware.CtxUserID).(string)

	challengeUUID, err := parseUUID(id)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid challenge id")
	}

	challenge, err := h.DB.Queries.GetChallenge(c.Request().Context(), challengeUUID)
	if err != nil {
		return echo.NewHTTPError(http.StatusNotFound, "challenge not found")
	}

	// 未公開でも、作者本人と admin は自分の draft を見られる。
	if !challenge.Published && role != "admin" && challenge.AuthorID.String() != userID {
		return echo.NewHTTPError(http.StatusNotFound, "challenge not found")
	}

	return c.JSON(http.StatusOK, challenge)
}

func (h *Handler) CreateChallenge(c echo.Context) error {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}

	var req service.CreateChallengeRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}
	if req.Title == "" || req.Type == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "title and type are required")
	}

	challenge, err := h.ChallengeService.CreateChallenge(c.Request().Context(), userID, req)
	if err != nil {
		slog.Error("CreateChallenge: service error", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to create challenge")
	}

	return c.JSON(http.StatusCreated, challenge)
}

func (h *Handler) UpdateChallenge(c echo.Context) error {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	role, _ := c.Get(middleware.CtxRole).(string)

	challengeID := c.Param("id")

	var req service.UpdateChallengeRequest
	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}

	challenge, err := h.ChallengeService.UpdateChallenge(c.Request().Context(), challengeID, userID, role, req)
	if err != nil {
		return respondServiceError("UpdateChallenge", err)
	}

	return c.JSON(http.StatusOK, challenge)
}

func (h *Handler) DeleteChallenge(c echo.Context) error {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	role, _ := c.Get(middleware.CtxRole).(string)

	challengeID := c.Param("id")

	if err := h.ChallengeService.DeleteChallenge(c.Request().Context(), challengeID, userID, role); err != nil {
		return respondServiceError("DeleteChallenge", err)
	}

	return c.NoContent(http.StatusNoContent)
}
func (h *Handler) UploadChallengeArtifact(c echo.Context) error {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	role, _ := c.Get(middleware.CtxRole).(string)

	challengeID := c.Param("id")

	if err := c.Request().ParseMultipartForm(32 << 20); err != nil {
		slog.Error("UploadChallengeArtifact: parse multipart form failed", "err", err)
		return echo.NewHTTPError(http.StatusBadRequest, "failed to parse multipart form")
	}
	slog.Info("multipart debug",
		"internal_port", c.FormValue("internal_port"),
		"multipart_form_nil", c.Request().MultipartForm == nil,
	)
	if c.Request().MultipartForm != nil {
		slog.Info("multipart values", "values", c.Request().MultipartForm.Value)
		slog.Info("multipart files", "files", c.Request().MultipartForm.File)
	}

	portStr := c.FormValue("internal_port")
	if portStr == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "internal_port is required")
	}
	internalPort, err := strconv.Atoi(portStr)
	if err != nil || internalPort <= 0 {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid internal_port")
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "file is required")
	}
	file, err := fileHeader.Open()
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to open uploaded file")
	}
	defer file.Close()

	challenge, err := h.ChallengeService.UploadArtifact(c.Request().Context(), challengeID, userID, role, file, internalPort)
	if err != nil {
		return respondServiceError("UploadChallengeArtifact", err)
	}

	return c.JSON(http.StatusOK, challenge)
}

func (h *Handler) PublishChallenge(c echo.Context) error {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	role, _ := c.Get(middleware.CtxRole).(string)

	challengeID := c.Param("id")

	challenge, err := h.ChallengeService.PublishChallenge(c.Request().Context(), challengeID, userID, role)
	if err != nil {
		return respondServiceError("PublishChallenge", err)
	}

	return c.JSON(http.StatusOK, challenge)
}

func (h *Handler) UnpublishChallenge(c echo.Context) error {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	role, _ := c.Get(middleware.CtxRole).(string)

	challengeID := c.Param("id")

	challenge, err := h.ChallengeService.UnpublishChallenge(c.Request().Context(), challengeID, userID, role)
	if err != nil {
		return respondServiceError("UnpublishChallenge", err)
	}

	return c.JSON(http.StatusOK, challenge)
}
