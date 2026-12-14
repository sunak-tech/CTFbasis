package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/middleware"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime"
	"github.com/sunak-tech/CTFbasis/api/internal/runtime/k8s"
	"github.com/sunak-tech/CTFbasis/api/internal/service"
)

type challengeView struct {
	sqlc.Challenge
	SharedURL string `json:"shared_url,omitempty"`
}

func (h *Handler) toChallengeView(ch sqlc.Challenge) challengeView {
	view := challengeView{Challenge: ch}
	if ch.Published && ch.Type == string(runtime.TypeWebShared) && h.Cfg != nil && h.Cfg.BaseDomain != "" {
		host := "web-" + ch.ID.String() + "." + h.Cfg.BaseDomain
		view.SharedURL = k8s.FormatChallengeURL(h.Cfg.IngressURLScheme, host, h.Cfg.IngressPublicPort)
	}
	return view
}

func (h *Handler) ListChallenges(c echo.Context) error {
	challenges, err := h.DB.Queries.ListPublishedChallenges(c.Request().Context())
	if err != nil {
		slog.Error("ListChallenges: db error", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list challenges")
	}
	views := make([]challengeView, 0, len(challenges))
	for _, ch := range challenges {
		views = append(views, h.toChallengeView(ch))
	}
	return c.JSON(http.StatusOK, views)
}

func (h *Handler) ListAuthorChallenges(c echo.Context) error {
	userID, ok := c.Get(middleware.CtxUserID).(string)
	if !ok || userID == "" {
		return echo.NewHTTPError(http.StatusUnauthorized, "unauthorized")
	}
	role, _ := c.Get(middleware.CtxRole).(string)

	var (
		challenges []sqlc.Challenge
		err        error
	)
	if role == "admin" {
		challenges, err = h.DB.Queries.ListAllChallenges(c.Request().Context())
	} else {
		authorUUID, parseErr := parseUUID(userID)
		if parseErr != nil {
			return echo.NewHTTPError(http.StatusUnauthorized, "invalid user id")
		}
		challenges, err = h.DB.Queries.ListChallengesByAuthor(c.Request().Context(), authorUUID)
	}
	if err != nil {
		slog.Error("ListAuthorChallenges: db error", "err", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "failed to list author challenges")
	}

	views := make([]challengeView, 0, len(challenges))
	for _, ch := range challenges {
		views = append(views, h.toChallengeView(ch))
	}
	return c.JSON(http.StatusOK, views)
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

	return c.JSON(http.StatusOK, h.toChallengeView(challenge))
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
		return respondServiceError("CreateChallenge", err)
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

	maxMB := 512
	if h.Cfg != nil && h.Cfg.MaxArtifactMB > 0 {
		maxMB = h.Cfg.MaxArtifactMB
	}
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, int64(maxMB)<<20)

	// ParseMultipartForm は /tmp に一時ファイルを作った上でさらに service 層でコピーする
	// 二重バッファリングになるため、MultipartReader で単一の一時ファイルへ直接ストリーミングする。
	mr, err := c.Request().MultipartReader()
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "failed to read multipart request")
	}

	tempDir := os.Getenv("ARTIFACT_TMP_DIR")
	if tempDir == "" {
		tempDir = os.TempDir()
	}

	var (
		portStr     string
		tempPath    string
		composeHash string
	)
	defer func() {
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
	}()

	for {
		part, partErr := mr.NextPart()
		if errors.Is(partErr, io.EOF) {
			break
		}
		if partErr != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(partErr, &maxBytesErr) {
				return echo.NewHTTPError(http.StatusRequestEntityTooLarge, "artifact exceeds maximum allowed size")
			}
			slog.Error("UploadChallengeArtifact: next part failed", "err", partErr)
			return echo.NewHTTPError(http.StatusBadRequest, "failed to parse multipart form")
		}

		switch part.FormName() {
		case "internal_port":
			raw, readErr := io.ReadAll(io.LimitReader(part, 64))
			_ = part.Close()
			if readErr != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "failed to read internal_port")
			}
			portStr = strings.TrimSpace(string(raw))
		case "file":
			if tempPath != "" {
				_ = os.Remove(tempPath)
				tempPath = ""
			}
			tempFile, createErr := os.CreateTemp(tempDir, "challenge-artifact-*.tar")
			if createErr != nil {
				_ = part.Close()
				slog.Error("UploadChallengeArtifact: create temp file failed", "err", createErr)
				return echo.NewHTTPError(http.StatusInternalServerError, "failed to store uploaded file")
			}
			tempPath = tempFile.Name()
			hasher := sha256.New()
			_, copyErr := io.Copy(io.MultiWriter(tempFile, hasher), part)
			closePartErr := part.Close()
			closeFileErr := tempFile.Close()
			if copyErr != nil {
				var maxBytesErr *http.MaxBytesError
				if errors.As(copyErr, &maxBytesErr) {
					return echo.NewHTTPError(http.StatusRequestEntityTooLarge, "artifact exceeds maximum allowed size")
				}
				slog.Error("UploadChallengeArtifact: stream file failed", "err", copyErr)
				return echo.NewHTTPError(http.StatusBadRequest, "failed to read uploaded file")
			}
			if closePartErr != nil || closeFileErr != nil {
				slog.Error("UploadChallengeArtifact: close uploaded file failed", "part_err", closePartErr, "file_err", closeFileErr)
				return echo.NewHTTPError(http.StatusInternalServerError, "failed to store uploaded file")
			}
			composeHash = hex.EncodeToString(hasher.Sum(nil))
		default:
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
		}
	}

	if portStr == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "internal_port is required")
	}
	internalPort, err := strconv.Atoi(portStr)
	if err != nil || internalPort < 1 || internalPort > 65535 {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid internal_port")
	}
	if tempPath == "" {
		return echo.NewHTTPError(http.StatusBadRequest, "file is required")
	}

	challenge, err := h.ChallengeService.UploadArtifactFromFile(c.Request().Context(), challengeID, userID, role, tempPath, composeHash, internalPort)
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
