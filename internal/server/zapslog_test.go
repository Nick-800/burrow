package server

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"go.uber.org/zap"
)

func TestZapToSlog(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	z := zap.New(newSlogCore(log)).Named("acme")
	z.Debug("noisy detail")
	z.With(zap.String("identifier", "myapp.burrow.example.com")).
		Error("could not get certificate", zap.Error(errors.New("challenge failed")), zap.Int("attempt", 2))
	out := buf.String()
	for _, want := range []string{
		"level=ERROR", `msg="certmagic: could not get certificate"`, "logger=acme",
		"identifier=myapp.burrow.example.com", `error="challenge failed"`, "attempt=2",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "noisy detail") {
		t.Errorf("debug logs should be dropped:\n%s", out)
	}
}
