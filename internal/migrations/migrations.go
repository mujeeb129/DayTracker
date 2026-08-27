// Package migrations embeds the SQL schema migrations so the binary can apply
// them itself at boot — no separate migration tool to install on the server.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
