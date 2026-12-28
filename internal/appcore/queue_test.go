package appcore

import (
	"reflect"
	"testing"
)

func TestReusableMessagesAreCleared(t *testing.T) {
	var actions messagePool[actionEnvelope]
	var events messagePool[internalEvent]
	for range 64 {
		a := actions.acquire()
		e := events.acquire()
		if !reflect.ValueOf(*a).IsZero() || !reflect.ValueOf(*e).IsZero() {
			t.Fatal("a reused queue slot contains data from an earlier message")
		}
		a.barrier, a.done = true, make(chan error, 1)
		a.action = Action{Type: ActionOpenSearch, Body: "document", Input: map[string]any{"field": "private"}}
		e.querySeq, e.actedRawQuery = 77, "previous query"
		actions.release(a)
		events.release(e)
	}
}

func BenchmarkCoreQueue(b *testing.B) {
	c := &Core{stopCh: make(chan struct{}), actionCh: make(chan *actionEnvelope, 1), eventCh: make(chan *internalEvent, 1)}
	b.Run("dispatch", func(b *testing.B) {
		for b.Loop() {
			c.Dispatch(Action{Type: ActionOpenSearch})
			actionSlots.release(<-c.actionCh)
		}
	})
	b.Run("emit", func(b *testing.B) {
		for b.Loop() {
			c.emitInternal(internalEvent{querySeq: 99})
			eventSlots.release(<-c.eventCh)
		}
	})
}
