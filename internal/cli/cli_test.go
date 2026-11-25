package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/cli"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
)

var createArgs = []string{"apps", "create", "--slug", "demo", "--name", "Demo", "--events-url", "https://demo.example/events",
	"--sender-name", "Equipe Demo", "--reply-to", "contato@demo.example", "--panel-url", "https://demo.example",
	"--invoice-description", "Licença de uso do Demo", "--trial-days", "7", "--trial-reminder-days", "3,1"}

func TestCLICreatePrintsSecret(t *testing.T) {
	reg := &apps.Registry{Pool: testdb.Fresh(t), Key: [32]byte{1}, Env: "prod"}
	var out, errOut bytes.Buffer
	if code := cli.Run(context.Background(), createArgs, &out, &errOut, reg); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut.String())
	}
	app, _ := reg.BySlug(context.Background(), "demo")
	secret, _ := reg.Secret(context.Background(), app.ID)
	if !strings.Contains(out.String(), string(secret)) {
		t.Fatalf("output does not show the secret:\n%s", out.String())
	}
	if app.Overrides.TrialDays == nil || *app.Overrides.TrialDays != 7 {
		t.Errorf("trial days override not saved: %+v", app.Overrides)
	}
}

func TestCLIListHidesSecret(t *testing.T) {
	reg := &apps.Registry{Pool: testdb.Fresh(t), Key: [32]byte{1}, Env: "prod"}
	var out, errOut bytes.Buffer
	cli.Run(context.Background(), createArgs, &out, &errOut, reg)
	app, _ := reg.BySlug(context.Background(), "demo")
	secret, _ := reg.Secret(context.Background(), app.ID)

	out.Reset()
	if code := cli.Run(context.Background(), []string{"apps", "list"}, &out, &errOut, reg); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out.String(), "demo") || strings.Contains(out.String(), string(secret)) {
		t.Fatalf("list output:\n%s", out.String())
	}
}

func TestCLIUnknownCommandExits2(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := cli.Run(context.Background(), []string{"voar"}, &out, &errOut, nil); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "apps create") {
		t.Errorf("help not printed to stderr: %q", errOut.String())
	}
	if code := cli.Run(context.Background(), nil, &out, &errOut, nil); code != 2 {
		t.Fatalf("no args exit %d, want 2", code)
	}
}
