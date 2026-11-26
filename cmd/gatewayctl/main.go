// O comando gatewayctl é a linha de comando da SyncForge para cadastrar e gerir as
// aplicações atendidas pelo gateway. Exemplo: gatewayctl apps list
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/database"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
)

func main() {
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuração inválida: %v\n", err)
		os.Exit(1)
	}
	pool, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	if err := database.Migrate(ctx, cfg.DatabaseURL); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	apps := application.New(pool, cfg.MasterKey, cfg.Env)
	code := application.RunCLI(ctx, os.Args[1:], os.Stdout, os.Stderr, apps)
	pool.Close()
	os.Exit(code)
}
