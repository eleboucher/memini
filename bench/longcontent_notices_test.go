package bench_test

import (
	"context"
	"reflect"
	"testing"
	"unicode/utf8"

	"github.com/eleboucher/memini/bench"
	"github.com/eleboucher/memini/internal/chunk"
	"github.com/eleboucher/memini/internal/config"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/service"
)

// noticeCodes lists the codes of ns in order; nil when there are none.
func noticeCodes(ns []service.Notice) []string {
	if len(ns) == 0 {
		return nil
	}
	codes := make([]string, 0, len(ns))
	for _, n := range ns {
		codes = append(codes, n.Code)
	}
	return codes
}

// TestLongContentNotices pins which write notices each long-content item earns, from its
// length alone: the classify limit (400) decides the unclassified notice and the embed
// cap (8000) decides the truncation notice.
func TestLongContentNotices(t *testing.T) {
	ds, _ := bench.LongContent()
	const classifyLimit, embedCap = 400, config.DefaultEmbedMaxItemChars

	t.Run("notice codes follow length", func(t *testing.T) {
		svc := service.New(gateStore(t), bench.OfflineEmbedder(256),
			service.WithEmbedMaxItemChars(config.DefaultEmbedMaxItemChars))
		ctx := context.Background()

		var short, mid, long, beyondChunk int
		for _, it := range ds.Items {
			n := utf8.RuneCountInString(it.Content)
			var wantUntiered, wantSemantic []string
			switch {
			case n <= classifyLimit:
				short++
			case n <= embedCap:
				mid++
				wantUntiered = []string{service.NoticeUnclassifiedWorking}
			default:
				long++
				wantUntiered = []string{service.NoticeEmbedTruncated, service.NoticeUnclassifiedWorking}
				wantSemantic = []string{service.NoticeEmbedTruncated}
			}
			if n > 1200 && n <= embedCap {
				beyondChunk++
			}

			var notices []service.Notice
			var tier memory.Tier
			if _, err := svc.Remember(ctx, service.RememberInput{
				Namespace: "longcontent-untiered", Content: it.Content,
				Notices: &notices, EffectiveTier: &tier,
			}); err != nil {
				t.Fatalf("%s untiered: %v", it.ID, err)
			}
			if got := noticeCodes(notices); !reflect.DeepEqual(got, wantUntiered) {
				t.Errorf("%s (%d chars) untiered notices = %v, want %v", it.ID, n, got, wantUntiered)
			}
			if n > classifyLimit && tier != memory.TierWorking {
				t.Errorf("%s (%d chars) untiered tier = %q, want working", it.ID, n, tier)
			}

			notices = nil
			if _, err := svc.Remember(ctx, service.RememberInput{
				Namespace: "longcontent-semantic", Content: it.Content, Tier: memory.TierSemantic,
				Notices: &notices,
			}); err != nil {
				t.Fatalf("%s semantic: %v", it.ID, err)
			}
			if got := noticeCodes(notices); !reflect.DeepEqual(got, wantSemantic) {
				t.Errorf("%s (%d chars) semantic notices = %v, want %v", it.ID, n, got, wantSemantic)
			}
		}
		svc.WaitBackground()

		if short != 4 || mid != 8 || long != 4 {
			t.Errorf("fixture columns = %d/%d/%d items, want 4/8/4", short, mid, long)
		}
		if beyondChunk < 1 {
			t.Errorf("fixture has no item between 1201 and %d characters", embedCap)
		}
	})

	t.Run("chunked embedding gives no embed notice", func(t *testing.T) {
		svc := service.New(gateStore(t), bench.OfflineEmbedder(256),
			service.WithEmbedMaxItemChars(config.DefaultEmbedMaxItemChars),
			service.WithChunkEmbed(chunk.DefaultConfig()))
		var content string
		for _, it := range ds.Items {
			if utf8.RuneCountInString(it.Content) > embedCap {
				content = it.Content
				break
			}
		}
		if content == "" {
			t.Fatal("fixture has no item over the embed cap")
		}
		var notices []service.Notice
		if _, err := svc.Remember(context.Background(), service.RememberInput{
			Namespace: "longcontent-semantic", Content: content, Tier: memory.TierSemantic, Notices: &notices,
		}); err != nil {
			t.Fatal(err)
		}
		svc.WaitBackground()
		if len(notices) != 0 {
			t.Errorf("chunked write notices = %v, want none", noticeCodes(notices))
		}
	})
}
