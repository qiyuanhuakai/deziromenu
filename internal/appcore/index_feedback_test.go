package appcore

import (
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"strings"
	"testing"
)

func TestIndexProblemsAreNotReadyLabels(t *testing.T) {
	c := &Core{}
	c.vm.ActiveLocale = "en"
	c.vm.ContentConfigured = true
	c.vm.IndexStatuses = []model.IndexStatus{{SourceID: "walk", State: model.SourceStateReady, ContentError: "missing"}}
	c.refreshIndexingProgressLocked()
	if c.vm.ContentIndexingStage != "error" || strings.Contains(c.vm.IndexingSummaryText, "0 items") {
		t.Fatalf("misleading ready message: %s / %s", c.vm.IndexingSummaryText, c.vm.ContentProgressText)
	}
	for state, want := range map[model.SourceState]string{model.SourceStateOffline: "offline", model.SourceStatePermissionDenied: "access", model.SourceStateDegraded: "limited"} {
		c.vm.IndexStatuses = []model.IndexStatus{{SourceID: "walk", State: model.SourceStateReady}, {SourceID: "aux", State: state}}
		c.refreshIndexingProgressLocked()
		if !strings.Contains(c.vm.IndexingSummaryText, want) || !strings.Contains(c.vm.IndexingSummaryText, "aux") || c.vm.IndexingActive {
			t.Fatalf("lost %v problem: %q", state, c.vm.IndexingSummaryText)
		}
	}
}
