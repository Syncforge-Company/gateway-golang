// Command gatewayctl is the SyncForge's command line to register and manage the
// applications served by the gateway. Example: gatewayctl apps list
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/cli"
	"github.com/Syncforge-Company/gateway-golang/internal/config"
	"github.com/Syncforge-Company/gateway-golang/internal/platform/postgres"
)

func main() {
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuração inválida: %v\n", err)
		os.Exit(1)
	}
	pool, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	if err := postgres.Migrate(ctx, cfg.DatabaseURL); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	reg := &apps.Registry{Pool: pool, Key: cfg.MasterKey, Env: cfg.Env}
	code := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr, reg)
	pool.Close()
	os.Exit(code)
}
