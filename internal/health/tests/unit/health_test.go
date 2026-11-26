package unit

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Syncforge-Company/gateway-golang/internal/health"
)

var t0 = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

func TestFreshBeatIsHealthy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.heartbeat")
	if err := health.Beat(path, t0); err != nil {
		t.Fatal(err)
	}
	if err := health.Check(path, time.Minute, t0.Add(59*time.Second)); err != nil {
		t.Fatalf("marca de 59 s atrás deu %v", err)
	}
}

func TestOldBeatIsUnhealthy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relay.heartbeat")
	if err := health.Beat(path, t0); err != nil {
		t.Fatal(err)
	}
	if err := health.Check(path, time.Minute, t0.Add(61*time.Second)); err == nil {
		t.Fatal("marca de 61 s atrás passou com limite de 1 min")
	}
}

func TestMissingOrBrokenBeatIsUnhealthy(t *testing.T) {
	dir := t.TempDir()
	if err := health.Check(filepath.Join(dir, "nunca-marcou"), time.Minute, t0); err == nil {
		t.Fatal("sem arquivo passou")
	}
	broken := filepath.Join(dir, "quebrado")
	if err := os.WriteFile(broken, []byte("não é um número"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := health.Check(broken, time.Minute, t0); err == nil {
		t.Fatal("arquivo quebrado passou")
	}
}
