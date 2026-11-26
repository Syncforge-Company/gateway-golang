package unit

import (
	"context"
	"errors"
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/modules/jobs"

	"github.com/Syncforge-Company/gateway-golang/internal/messaging/rabbitmq"
	"github.com/Syncforge-Company/gateway-golang/internal/modules/autopay"
)

type fakeJobs struct{ ran []string }

func (f *fakeJobs) job(name string) func(context.Context) error {
	return func(context.Context) error { f.ran = append(f.ran, name); return nil }
}

func (f *fakeJobs) table() map[string]func(context.Context) error {
	t := map[string]func(context.Context) error{}
	for _, n := range jobs.JobNames {
		t[n] = f.job(n)
	}
	return t
}

func TestUnknownJobIsPermanent(t *testing.T) {
	f := &fakeJobs{}
	h := jobs.BillingHandler(f.table())
	err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "job.voar"})
	if !errors.Is(err, rabbitmq.ErrPermanent) {
		t.Fatalf("err = %v", err)
	}
	if err := h(context.Background(), nil, rabbitmq.Message{RoutingKey: "job.retry_charges"}); err != nil || len(f.ran) != 1 || f.ran[0] != "retry_charges" {
		t.Fatalf("err=%v ran=%v", err, f.ran)
	}
}

func TestJobTableCoversEveryJob(t *testing.T) {
	table := jobs.JobsOf(&jobs.Service{}, &autopay.Service{})
	for _, n := range jobs.JobNames {
		if table[n] == nil {
			t.Errorf("job %s has no use case", n)
		}
	}
}
