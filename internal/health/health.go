// O pacote health é o healthcheck dos programas que não servem HTTP (relay, worker e
// scheduler). Enquanto o laço do programa anda e dá certo, ele grava a hora num arquivo
// (Beat); o subcomando "healthcheck", que o Docker roda dentro do container, confere se
// essa hora é recente (Check). A imagem não tem shell nem curl, então o próprio binário
// faz a conferência, como a api faz com o /healthz.
package health

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Path é o arquivo de batimento do programa: /tmp/<programa>.heartbeat, ou o que vier
// em GATEWAY_HEARTBEAT_DIR quando definido.
func Path(program string) string {
	dir := os.Getenv("GATEWAY_HEARTBEAT_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, program+".heartbeat")
}

// Beat grava now no arquivo. Grava num arquivo temporário e renomeia, para quem lê
// nunca pegar o arquivo pela metade.
func Beat(path string, now time.Time) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(now.Unix(), 10)), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Check devolve erro quando o último batimento tem mais de maxAge, ou quando não há
// batimento legível.
func Check(path string, maxAge time.Duration, now time.Time) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("sem batimento: %w", err)
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return fmt.Errorf("batimento ilegível: %w", err)
	}
	if age := now.Sub(time.Unix(sec, 0)); age > maxAge {
		return fmt.Errorf("último batimento há %s (limite %s)", age.Round(time.Second), maxAge)
	}
	return nil
}

// Command é o subcomando "healthcheck": 0 quando o batimento está em dia, 1 quando não.
func Command(program string, maxAge time.Duration) int {
	if err := Check(Path(program), maxAge, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, program+":", err)
		return 1
	}
	return 0
}

// Every chama ok a cada intervalo até ctx acabar e marca o batimento quando ok não
// devolve erro. Serve ao programa sem laço próprio para marcar (o worker).
func Every(ctx context.Context, program string, interval time.Duration, ok func(context.Context) error) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if ok(ctx) == nil {
			_ = Beat(Path(program), time.Now())
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
