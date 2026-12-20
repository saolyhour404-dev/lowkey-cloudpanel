// Package migrations embeds the SQL migration files into the API binary.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
