package handler

import "github.com/labstack/echo/v4"

func ListChallenges(c echo.Context) error {
	// TODO: GET /api/challenges でチャレンジ一覧（player）を返す。
	return echo.ErrNotImplemented
}

func CreateChallenge(c echo.Context) error {
	// TODO: POST /api/challenges でチャレンジ登録（author）を行う。
	return echo.ErrNotImplemented
}

func GetChallenge(c echo.Context) error {
	// TODO: GET /api/challenges/:id でチャレンジ詳細を返す。
	return echo.ErrNotImplemented
}

func UpdateChallenge(c echo.Context) error {
	// TODO: PATCH /api/challenges/:id でチャレンジ更新（author）を行う。
	return echo.ErrNotImplemented
}

func DeleteChallenge(c echo.Context) error {
	// TODO: DELETE /api/challenges/:id でチャレンジ削除（admin）を行う。
	return echo.ErrNotImplemented
}

func PublishChallenge(c echo.Context) error {
	// TODO: POST /api/challenges/:id/publish でチャレンジ公開（author）を行う。
	return echo.ErrNotImplemented
}

func UploadChallengeArtifact(c echo.Context) error {
	// TODO: POST /api/challenges/:id/artifact でイメージ・Compose をアップロードする。
	return echo.ErrNotImplemented
}
