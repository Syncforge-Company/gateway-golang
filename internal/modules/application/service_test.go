package application_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/entities"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/application"
	"github.com/Syncforge-Company/gateway-golang/internal/testdb"
	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

var ctx = context.Background()

func newApp(slug string) entities.NewApplication {
	return entities.NewApplication{
		Slug: slug, Name: "App " + slug, EventsURL: "https://" + slug + ".example/events", SenderName: "Equipe",
		ReplyTo: "contato@" + slug + ".example", PanelURL: "https://" + slug + ".example", InvoiceDescription: "Licença",
	}
}

func TestCreateRevealsSecretOnceAndStoresSealed(t *testing.T) {
	pool := testdb.Fresh(t)
	reg := application.New(pool, [32]byte{7}, "prod")
	app, secret, err := reg.Create(ctx, newApp("demo"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(secret)
	if err != nil || len(raw) != 32 {
		t.Fatalf("secret %q is not base64url of 32 bytes", secret)
	}
	var sealed []byte
	_ = pool.QueryRow(ctx, `SELECT secret_sealed FROM applications WHERE id = $1`, app.ID).Scan(&sealed)
	if bytes.Contains(sealed, []byte(secret)) {
		t.Fatal("the column stores the secret in clear text")
	}
	got, err := reg.Secret(ctx, app.ID)
	if err != nil || string(got) != secret {
		t.Fatalf("Secret = %q, %v", got, err)
	}
	if byslug, err := reg.BySlug(ctx, "demo"); err != nil || byslug.ID != app.ID || !byslug.Active {
		t.Fatalf("BySlug = %+v, %v", byslug, err)
	}
}

func TestSlugUnique(t *testing.T) {
	pool := testdb.Fresh(t)
	reg := application.New(pool, [32]byte{7}, "prod")
	if _, _, err := reg.Create(ctx, newApp("demo")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := reg.Create(ctx, newApp("demo")); !errors.Is(err, utils.ErrSlugTaken) {
		t.Fatalf("second create err = %v, want ErrSlugTaken", err)
	}
}

func TestRotateSecretChangesIt(t *testing.T) {
	pool := testdb.Fresh(t)
	reg := application.New(pool, [32]byte{7}, "prod")
	app, first, _ := reg.Create(ctx, newApp("demo"))
	second, err := reg.RotateSecret(ctx, "demo")
	if err != nil || second == first {
		t.Fatalf("RotateSecret = %q, %v", second, err)
	}
	got, _ := reg.Secret(ctx, app.ID)
	if string(got) != second {
		t.Fatal("Secret does not return the rotated value")
	}
}

func TestUpdateAndDeactivate(t *testing.T) {
	pool := testdb.Fresh(t)
	reg := application.New(pool, [32]byte{7}, "prod")
	_, _, _ = reg.Create(ctx, newApp("demo"))
	lead := 7
	name := "Demo Novo"
	app, err := reg.Update(ctx, "demo", application.Patch{Name: &name, Overrides: &entities.PolicyOverrides{InvoiceLeadDays: &lead}})
	if err != nil || app.Name != name || app.Overrides.InvoiceLeadDays == nil || *app.Overrides.InvoiceLeadDays != 7 {
		t.Fatalf("Update = %+v, %v", app, err)
	}
	bad := 1
	if _, err := reg.Update(ctx, "demo", application.Patch{Overrides: &entities.PolicyOverrides{InvoiceLeadDays: &bad}}); err == nil {
		t.Fatal("Update accepted lead 1")
	}
	if err := reg.SetActive(ctx, "demo", false); err != nil {
		t.Fatal(err)
	}
	if a, _ := reg.BySlug(ctx, "demo"); a.Active {
		t.Fatal("still active")
	}
	if _, err := reg.BySlug(ctx, "nope"); !errors.Is(err, utils.ErrApplicationNotFound) {
		t.Fatalf("unknown slug err = %v", err)
	}
}
