package migrations

import "embed"

// FS embeds all SQL migration files in this directory for automatic startup migrations.
//
//go:embed *.sql
var FS embed.FS
