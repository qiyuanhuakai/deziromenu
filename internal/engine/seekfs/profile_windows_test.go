package seekfs

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"golang.org/x/sys/windows"
)

func TestPortableSessionNamespaces(t *testing.T) {
	a := tempPaths(t, t.TempDir())
	b := tempPaths(t, t.TempDir())
	same, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: filepath.Join(a.EngineStateDir, "..")})
	if err != nil {
		t.Fatal(err)
	}
	const installed SessionProfile = ""
	idA, idB := SessionProfile(a.PortableID), SessionProfile(b.PortableID)
	if idA == "" || idA == idB || !idA.valid() || !idB.valid() || same.PortableID != a.PortableID || !strings.HasSuffix(a.IPCAddress, "-"+a.PortableID) {
		t.Fatal("portable namespace mismatch")
	}
	sid, err := currentSID()
	if err != nil {
		t.Fatal(err)
	}
	original, err := installed.controlPipe()
	if err != nil || original != `\\.\pipe\deziromenu-seekfs-control-`+sid {
		t.Fatalf("installed controller changed: %v", err)
	}
	for _, id := range []SessionProfile{"..", "0123456789012345678z", "0123456789012345678/", "01234567890123456789 ", "0123456789012345678\x00"} {
		if _, err := id.ownerKey(); err == nil {
			t.Fatalf("accepted invalid profile %q", id)
		}
	}
	// Serve only the synthetic portable controller. Neither test case
	// should connect to the installed profile, even if it is running.
	name, err := idA.controlPipe()
	if err != nil || name != original+"-"+a.PortableID {
		t.Fatal(name, err)
	}
	ln, err := platform.ListenIPC(name)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer func() { ln.Close(); <-done }()
	go func() {
		defer close(done)
		v := &volumeSession{ctx: context.Background()}
		defer v.stop()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			if serveControl(conn, v) {
				return
			}
		}
	}()
	ctx, doneProbing := context.WithTimeout(t.Context(), 5*time.Second)
	defer doneProbing()
	if idA.NeedsConsent(ctx) || !idB.NeedsConsent(ctx) {
		t.Fatal("consent leaked across profiles")
	}
	if _, managed, _, err := idB.findService(ctx, "", true); managed || !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Fatalf("unexpected fallback for portable profile: %t %v", managed, err)
	}
	a.IPCAddress = b.IPCAddress
	for _, owner := range []model.OwnerMode{model.OwnerModeGUI, model.OwnerModeDaemon} {
		eng, err := openWithService(a, "test", owner, "", "")
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer eng.Close()
			eventually(t, "matched parked controller", func() bool {
				eng.mu.RLock()
				defer eng.mu.RUnlock()
				return eng.profile == idA && eng.helper.Available && eng.remote.controller > 0 && eng.remote.pid == 0
			})
		}()
	}
	if err := idB.StopSession(ctx); err != nil || idA.NeedsConsent(ctx) {
		t.Fatal("unrelated profile closed the controller", err)
	}
	if err := idA.ParkSession(ctx); err != nil || idA.NeedsConsent(ctx) {
		t.Fatal("park lost the grant", err)
	}
	if err := idA.StopSession(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("profile controller was not stopped")
	}
}
