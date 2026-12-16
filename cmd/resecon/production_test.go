//go:build !resecon_debug

package main

import (
	"strings"
	"testing"

	"github.com/Igoatyouu/resecon/internal/i18n"
)

func TestNoProductionDiagnostics(t *testing.T) {
	if strings.Contains(i18n.T("cli.usage"), "debug") {
		t.Error("normal build advertises debug")
	}
	if err := runDebug([]string{"dump", "-server", "invalid address"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("debug handler was enabled: %v", err)
	}
}
