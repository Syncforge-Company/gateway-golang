// O pacote migrations embute os arquivos SQL versionados, então todo binário leva o seu schema.
package migrations

import "embed"

// FS guarda os arquivos *.sql, aplicados em ordem pelo goose.
//
//go:embed *.sql
var FS embed.FS
