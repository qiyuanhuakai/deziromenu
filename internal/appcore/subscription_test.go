package appcore

import (
	"testing"
	"testing/synctest"
)

// Render holds its window binding lock until Subscribe returns. A callback
// waiting for that lock must not prevent registration or the next publication.
func TestSubscribeDuringWindowMount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &Core{subscribers: make(map[uint64]*subscriber), stopCh: make(chan struct{})}
		c.vm.SelectedFiles = []string{"original"}
		c.publishLocked(false)
		for range 16 {
			mounted := make(chan func(), 1)
			release := make(chan struct{})
			var received []uint64
			go func() {
				mounted <- c.Subscribe(func(vm ViewModel) {
					<-release
					received = append(received, vm.Revision)
					vm.SelectedFiles[0] = "local"
				})
			}()
			for range 16 {
				c.publishLocked(false)
			}
			synctest.Wait()
			if len(mounted) == 0 {
				close(release)
				(<-mounted)()
				t.Fatal("registration waited for the window callback")
			}
			// The first delivery is still waiting for Render to finish.
			for range 16 {
				c.publishLocked(false)
			}
			close(release)
			synctest.Wait()
			(<-mounted)()
			if len(received) != 2 || received[0] >= received[1] || received[1] != c.vm.Revision {
				t.Fatalf("expected initial and latest revision, got %v (latest %d)", received, c.vm.Revision)
			}
			if c.Snapshot().SelectedFiles[0] != "original" {
				t.Fatal("callback modified the shared snapshot")
			}
		}
	})
}

func TestSubscribeWindowShutdown(t *testing.T) {
	c, err := New(CoreOptions{Desktop: newMockDesktop()})
	if err != nil {
		t.Fatal(err)
	}
	unsubscribe := c.Subscribe(func(ViewModel) {})
	c.Close()
	unsubscribe()
	unsubscribe()
	late := c.Subscribe(func(ViewModel) { t.Error("delivery after shutdown") })
	late()
	if len(c.subscribers) != 0 {
		t.Fatal("subscriber retained after shutdown")
	}
}

func TestSubscribeShutdownWhileDelivering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := New(CoreOptions{Desktop: newMockDesktop()})
		if err != nil {
			t.Fatal(err)
		}
		entered := make(chan struct{})
		release := make(chan struct{})
		calls := 0
		unsubscribe := c.Subscribe(func(ViewModel) {
			calls++
			if calls == 1 {
				close(entered)
				<-release
			}
		})
		<-entered
		c.publishLocked(false)
		closed := make(chan struct{})
		detached := make(chan struct{})
		go func() { c.Close(); close(closed) }()
		synctest.Wait()
		go func() { unsubscribe(); close(detached) }()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("shutdown did not wait for the active callback")
		case <-detached:
			t.Error("unsubscribe did not wait for the active callback")
		default:
		}
		close(release)
		<-closed
		<-detached
		if calls != 1 {
			t.Fatal("queued callback delivered after shutdown")
		}
	})
}
