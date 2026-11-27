// O comando gatewayctl é a linha de comando da SyncForge para cadastrar e gerir as
// aplicações atendidas pelo gateway e falar com o banco. Exemplos: gatewayctl apps list,
// gatewayctl inter token
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Syncforge-Company/gateway-golang/internal/bank/inter"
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
	if len(os.Args) > 1 && os.Args[1] == "inter" { // não usa o banco de dados
		if cfg.BankProvider != "inter" {
			fmt.Fprintln(os.Stderr, "gatewayctl inter precisa de GATEWAY_BANK=inter e das variáveis do Inter")
			os.Exit(1)
		}
		client, err := inter.New(cfg.Inter, cfg.PublicURL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			os.Exit(1)
		}
		os.Exit(inter.RunCLI(ctx, os.Args[2:], os.Stdout, os.Stderr, client))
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
