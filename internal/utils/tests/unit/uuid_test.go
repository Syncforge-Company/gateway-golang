package unit

import (
	"testing"

	"github.com/Syncforge-Company/gateway-golang/internal/utils"
)

func TestIsUUID(t *testing.T) {
	ok := []string{"6f1c2a3b-0000-4000-8000-000000000000", "6F1C2A3B-ABCD-4EF0-8000-0123456789AB", utils.NewUUID()}
	for _, s := range ok {
		if !utils.IsUUID(s) {
			t.Errorf("%q recusado", s)
		}
	}
	bad := []string{"", "nao-existe", "6f1c2a3b000040008000000000000000", "6f1c2a3b-0000-4000-8000-00000000000g", "6f1c2a3b-0000-4000-8000-0000000000000", "' OR 1=1 --"}
	for _, s := range bad {
		if utils.IsUUID(s) {
			t.Errorf("%q aceito", s)
		}
	}
}
