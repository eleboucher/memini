package service

import (
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/memory"
)

func TestSharedCaptureHome(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	src := func(home string) *memory.Memory {
		m := &memory.Memory{Metadata: map[string]any{}, CreatedAt: since.Add(time.Hour)}
		if home != "" {
			m.Metadata[MetaCaptureHome] = home
		}
		return m
	}
	on := &Service{personalToHome: true, personalToHomeSince: since}
	old := src("people/alice")
	old.CreatedAt = since.Add(-time.Hour)
	for name, tc := range map[string]struct {
		svc   *Service
		batch []*memory.Memory
		want  string
	}{
		"one home":           {on, []*memory.Memory{src("people/alice"), src("people/alice")}, "people/alice"},
		"two homes":          {on, []*memory.Memory{src("people/alice"), src("people/bob")}, ""},
		"a source with none": {on, []*memory.Memory{src("people/alice"), src("")}, ""},
		"home is the ns":     {on, []*memory.Memory{src("acme/app")}, ""},
		"option off":         {&Service{}, []*memory.Memory{src("people/alice")}, ""},
		"captured before":    {on, []*memory.Memory{src("people/alice"), old}, ""},
	} {
		if got := tc.svc.sharedCaptureHome(tc.batch, "acme/app"); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
