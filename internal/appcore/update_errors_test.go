package appcore

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

func TestLocalizedUpdateLimit(t *testing.T) {
	retry := time.Date(2026, 12, 15, 10, 10, 49, 0, time.UTC)
	local := retry.Local().Format(time.DateTime)
	var noToastTimer time.Duration
	for _, locale := range i18n.SupportedLocales() {
		c := Core{opts: CoreOptions{Now: time.Now, ToastDurationOverride: &noToastTimer}}
		c.vm.ActiveLocale = locale
		for _, tc := range []struct {
			e    *updater.APIAccessError
			want string
		}{
			{&updater.APIAccessError{StatusCode: 429, RetryAt: retry}, i18n.Tf(locale, "update.api_retry", local)},
			{&updater.APIAccessError{StatusCode: 403}, i18n.T(locale, "update.api_denied")},
		} {
			c.handleUpdateCheckedLocked(internalEvent{err: fmt.Errorf("check: %w", tc.e)})
			if c.vm.UpdateStatus.State != model.UpdateStateError || c.vm.UpdateStatus.Error != tc.want || c.vm.Toast == nil || !strings.Contains(c.vm.Toast.Message, tc.want) || !strings.Contains(tc.want, "GitHub") || (!tc.e.RetryAt.IsZero() && !strings.Contains(tc.want, local)) {
				t.Fatalf("%s %s toast=%+v", locale, c.vm.UpdateStatus.Error, c.vm.Toast)
			}
		}
		c.handleUpdateCheckedLocked(internalEvent{})
		if c.vm.UpdateStatus.State != model.UpdateStateUpToDate || c.vm.UpdateStatus.Error != "" {
			t.Fatal(c.vm.UpdateStatus)
		}
	}
}

type heldUpdate chan context.Context

func (h heldUpdate) RoundTrip(r *http.Request) (*http.Response, error) {
	h <- r.Context()
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestChannelChangeRejectsOldCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var noTimer time.Duration
	reqs := make(heldUpdate, 1)
	c := Core{
		opts:    CoreOptions{Now: time.Now, ToastDurationOverride: &noTimer},
		updater: updater.New(updater.Options{HTTPClient: &http.Client{Transport: reqs}}),
		loopCtx: ctx, eventCh: make(chan internalEvent, 2),
	}
	toggle := func(enabled bool) {
		t.Helper()
		if err := c.handleActionLocked(Action{Type: ActionSetPreviewChannel, Enabled: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	toggle(true)
	c.vm.UpdateStatus.State = model.UpdateStateAvailable
	c.vm.UpdateStatus.Available = &model.UpdateInfo{Version: "0.2.0-alpha.5"}
	if err := c.handleCheckUpdatesLocked(true); err != nil {
		t.Fatal(err)
	}
	var request context.Context
	select {
	case request = <-reqs:
	case <-time.After(2 * time.Second):
		t.Fatal("no preview request")
	}
	if c.vm.UpdateStatus.Available != nil {
		t.Error("old download action still available during recheck")
	}
	toggle(false)
	toggle(true)
	if request.Err() == nil {
		t.Error("old preview request still active")
		cancel()
	}
	select {
	case event := <-c.eventCh:
		c.handleUpdateCheckedLocked(event)
	case <-time.After(2 * time.Second):
		t.Fatal("no completion")
	}
	if c.vm.UpdateStatus.State != model.UpdateStateIdle || c.vm.UpdateStatus.LastCheckedAt != nil || c.vm.Toast != nil || c.vm.UpdateStatus.CurrentVersion != model.AppVersion {
		t.Fatalf("stale completion updated the new channel: %+v", c.vm.UpdateStatus)
	}
	for _, s := range []model.UpdateState{model.UpdateStateDownloading, model.UpdateStateVerifying, model.UpdateStateInstalling} {
		c.vm.UpdateStatus.State = s
		c.vm.UpdateStatus.Available = &model.UpdateInfo{Version: "0.2.0-alpha.5"}
		_ = c.handleSkipUpdateLocked()
		if c.vm.UpdateStatus.State != s || c.config.AutoUpdate.SkippedVersion != "" {
			t.Errorf("late skip interrupted %s", s)
		}
	}
}

func TestPreviewChannelCommit(t *testing.T) {
	for _, tc := range []struct{ name, invalid string }{
		{"newer", fmt.Sprintf("schema_version = %d\n", model.ConfigSchemaVersion+1)},
		{"corrupt", "this is not TOML"},
		{"unreadable", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var noTimer time.Duration
			file := filepath.Join(t.TempDir(), "config.toml")
			c := Core{opts: CoreOptions{Now: time.Now, ToastDurationOverride: &noTimer}, config: persistence.DefaultConfig(), updater: updater.New(updater.Options{})}
			c.recentErrors = map[model.ErrorCode]int{}
			c.opts.Paths.ConfigFile = file
			c.config.AutoUpdate.Channel = "stable"
			c.vm.ActiveLocale = model.LangZhCN
			c.vm.AutoUpdate = c.config.AutoUpdate
			c.vm.UpdateStatus.State = model.UpdateStateUpToDate
			if tc.invalid != "" {
				if err := os.WriteFile(file, []byte(tc.invalid), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(file, 0700); err != nil {
				t.Fatal(err)
			}
			if err := c.handleActionLocked(Action{Type: ActionSetPreviewChannel, Enabled: true}); err == nil {
				t.Error("enabled preview without compatible settings")
			}
			if c.config.AutoUpdate.Channel != "stable" || c.vm.AutoUpdate.Channel != "stable" || c.vm.Toast == nil || c.vm.UpdateStatus.State != model.UpdateStateUpToDate {
				t.Errorf("failed change affected running configuration, channel=%q toast=%v", c.config.AutoUpdate.Channel, c.vm.Toast)
			}
			if tc.invalid != "" {
				if b, err := os.ReadFile(file); err != nil || string(b) != tc.invalid {
					t.Fatal("incompatible config overwritten")
				}
			}
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			if err := c.handleActionLocked(Action{Type: ActionSetPreviewChannel, Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if got, err := persistence.LoadConfig(file); err != nil || got.AutoUpdate.Channel != "preview" || c.config.AutoUpdate.Channel != "preview" {
				t.Fatal(got.AutoUpdate.Channel, err)
			}
			// Switching back edits only the channel in the valid file.
			changed := persistence.DefaultConfig()
			changed.AutoUpdate.Channel = "preview"
			changed.Appearance.FontSize = 16
			if err := persistence.SaveConfig(file, changed); err != nil {
				t.Fatal(err)
			}
			if err := c.handleActionLocked(Action{Type: ActionSetPreviewChannel}); err != nil {
				t.Fatal(err)
			}
			got, err := persistence.LoadConfig(file)
			if err != nil || got.AutoUpdate.Channel != "stable" || got.Appearance.FontSize != 16 || c.config.AutoUpdate.Channel != "stable" {
				t.Fatal("failed to preserve settings on opt-out", got.AutoUpdate.Channel, got.Appearance.FontSize, err)
			}
		})
	}
}
