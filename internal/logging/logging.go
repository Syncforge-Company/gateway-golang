// O pacote logging monta o logger em JSON que todo programa usa.
package logging

import (
	"log/slog"
	"os"
	"strings"
)

// New devolve um logger em JSON na saída padrão, no nível dado ("debug", "info",
// "warn", "error"); qualquer outro valor vale "info".
func New(level string) *slog.Logger {
	var l slog.Level
	switch strings.ToLower(level) {
	case "debug":
		l = slog.LevelDebug
	case "warn":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
