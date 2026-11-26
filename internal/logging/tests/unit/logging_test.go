package unit

import (
	"context"
	"log/slog"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/logging"
)

func TestNewUsesLevel(t *testing.T) {
	cases := map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError, "": slog.LevelInfo, "xyz": slog.LevelInfo}
	for in, want := range cases {
		l := logging.New(in)
		if !l.Enabled(context.Background(), want) {
			t.Errorf("New(%q) should enable %v", in, want)
		}
		if want > slog.LevelDebug && l.Enabled(context.Background(), want-4) {
			t.Errorf("New(%q) should not enable %v", in, want-4)
		}
	}
}
