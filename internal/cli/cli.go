// Package cli is the gatewayctl command line: the SyncForge registers and manages its
// applications with it. The logic lives here, testable with args, stdout and stderr;
// cmd/gatewayctl only wires it up.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/Syncforge-Company/gateway-golang/internal/apps"
	"github.com/Syncforge-Company/gateway-golang/internal/entities"
)

const usage = `uso: gatewayctl <comando>

  apps create --slug S --name N --events-url URL --sender-name N --reply-to EMAIL
              --panel-url URL --invoice-description TEXTO
              [--trial-days N --grace-days N --invoice-lead-days N --due-reminder-days N --trial-reminder-days 3,1]
  apps list
  apps rotate-secret <slug>
  apps update <slug> [as mesmas flags do create, só as que mudam]
  apps deactivate <slug>
  apps activate <slug>
`

// Exit codes: 0 success, 1 runtime error, 2 wrong usage.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// Run executes one command and returns the process exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer, reg *apps.Registry) int {
	if len(args) < 2 || args[0] != "apps" {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	cmd, rest := args[1], args[2:]
	var err error
	switch cmd {
	case "create":
		err = create(ctx, rest, stdout, reg)
	case "list":
		err = list(ctx, stdout, reg)
	case "rotate-secret":
		err = withSlug(rest, func(slug string) error {
			secret, err := reg.RotateSecret(ctx, slug)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "novo segredo de %s (guarde agora, ele não aparece de novo):\n%s\n", slug, secret)
			return nil
		})
	case "update":
		err = update(ctx, rest, stdout, reg)
	case "deactivate", "activate":
		err = withSlug(rest, func(slug string) error {
			if err := reg.SetActive(ctx, slug, cmd == "activate"); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "%s: %s\n", slug, map[bool]string{true: "ativada", false: "desativada"}[cmd == "activate"])
			return nil
		})
	default:
		fmt.Fprint(stderr, usage)
		return exitUsage
	}

	var ue usageError
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &ue):
		fmt.Fprintf(stderr, "%v\n\n%s", err, usage)
		return exitUsage
	default:
		fmt.Fprintf(stderr, "erro: %v\n", err)
		return exitError
	}
}

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func withSlug(rest []string, fn func(string) error) error {
	if len(rest) != 1 {
		return usageError{"informe o slug da aplicação"}
	}
	return fn(rest[0])
}

// appFlags declares the flags shared by create and update.
type appFlags struct {
	fs                                                         *flag.FlagSet
	slug, name, eventsURL, senderName, replyTo, panelURL, desc string
	trialDays, graceDays, leadDays, dueReminderDays            int
	trialReminders                                             string
}

func newAppFlags(name string) *appFlags {
	f := &appFlags{fs: flag.NewFlagSet(name, flag.ContinueOnError)}
	f.fs.SetOutput(io.Discard)
	f.fs.StringVar(&f.slug, "slug", "", "")
	f.fs.StringVar(&f.name, "name", "", "")
	f.fs.StringVar(&f.eventsURL, "events-url", "", "")
	f.fs.StringVar(&f.senderName, "sender-name", "", "")
	f.fs.StringVar(&f.replyTo, "reply-to", "", "")
	f.fs.StringVar(&f.panelURL, "panel-url", "", "")
	f.fs.StringVar(&f.desc, "invoice-description", "", "")
	f.fs.IntVar(&f.trialDays, "trial-days", 0, "")
	f.fs.IntVar(&f.graceDays, "grace-days", 0, "")
	f.fs.IntVar(&f.leadDays, "invoice-lead-days", 0, "")
	f.fs.IntVar(&f.dueReminderDays, "due-reminder-days", 0, "")
	f.fs.StringVar(&f.trialReminders, "trial-reminder-days", "", "")
	return f
}

// set reports which flags were given, so update changes only those.
func (f *appFlags) set() map[string]bool {
	given := map[string]bool{}
	f.fs.Visit(func(fl *flag.Flag) { given[fl.Name] = true })
	return given
}

func (f *appFlags) overrides(given map[string]bool) (entities.PolicyOverrides, error) {
	var o entities.PolicyOverrides
	intp := func(v int) *int { return &v }
	if given["trial-days"] {
		o.TrialDays = intp(f.trialDays)
	}
	if given["grace-days"] {
		o.GraceDays = intp(f.graceDays)
	}
	if given["invoice-lead-days"] {
		o.InvoiceLeadDays = intp(f.leadDays)
	}
	if given["due-reminder-days"] {
		o.DueReminderDays = intp(f.dueReminderDays)
	}
	if given["trial-reminder-days"] {
		for _, part := range strings.Split(f.trialReminders, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				return o, usageError{fmt.Sprintf("--trial-reminder-days inválido: %q", f.trialReminders)}
			}
			o.TrialReminderDays = append(o.TrialReminderDays, n)
		}
	}
	return o, nil
}

func create(ctx context.Context, rest []string, stdout io.Writer, reg *apps.Registry) error {
	f := newAppFlags("create")
	if err := f.fs.Parse(rest); err != nil {
		return usageError{err.Error()}
	}
	o, err := f.overrides(f.set())
	if err != nil {
		return err
	}
	app, secret, err := reg.Create(ctx, entities.NewApplication{
		Slug: f.slug, Name: f.name, EventsURL: f.eventsURL, SenderName: f.senderName, ReplyTo: f.replyTo,
		PanelURL: f.panelURL, InvoiceDescription: f.desc, Overrides: o,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "aplicação criada: %s (%s)\nsegredo (guarde agora, ele não aparece de novo):\n%s\n", app.Slug, app.ID, secret)
	return nil
}

func update(ctx context.Context, rest []string, stdout io.Writer, reg *apps.Registry) error {
	if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
		return usageError{"informe o slug da aplicação antes das flags"}
	}
	slug := rest[0]
	f := newAppFlags("update")
	if err := f.fs.Parse(rest[1:]); err != nil {
		return usageError{err.Error()}
	}
	given := f.set()
	var p apps.Patch
	str := func(name string, v string, dst **string) {
		if given[name] {
			*dst = &v
		}
	}
	str("name", f.name, &p.Name)
	str("events-url", f.eventsURL, &p.EventsURL)
	str("sender-name", f.senderName, &p.SenderName)
	str("reply-to", f.replyTo, &p.ReplyTo)
	str("panel-url", f.panelURL, &p.PanelURL)
	str("invoice-description", f.desc, &p.InvoiceDescription)
	o, err := f.overrides(given)
	if err != nil {
		return err
	}
	p.Overrides = &o
	app, err := reg.Update(ctx, slug, p)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "aplicação atualizada: %s\n", app.Slug)
	return nil
}

func list(ctx context.Context, stdout io.Writer, reg *apps.Registry) error {
	all, err := reg.List(ctx)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "SLUG\tNOME\tATIVA\tEVENTOS")
	for _, a := range all {
		fmt.Fprintf(w, "%s\t%s\t%v\t%s\n", a.Slug, a.Name, a.Active, a.EventsURL)
	}
	return w.Flush()
}
