//go:build !chaos

package chaos_test

import (
	"testing"

	"example.com/payd/internal/chaos"
)

func TestDisabledByDefault(t *testing.T) {
	if chaos.Enabled {
		t.Fatal("chaos.Enabled must be false without -tags=chaos")
	}
	var inj *chaos.Injector
	if err := inj.Inject(t.Context(), "acquirer.authorize"); err != nil {
		t.Errorf("Inject on default build returned %v, want nil", err)
	}
}
