package mcppolicy

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

// Store is owned only by the menu. Disabling a grant is serialized against
// a concurrent approval. Reads on the render path do not touch disk.
type Store struct {
	state   string
	mu      sync.Mutex
	private bool
	current atomic.Pointer[Policy]
}

func Open(state string) *Store {
	s := &Store{state: state}
	p := Load(state)
	s.current.Store(&p)
	return s
}
func (s *Store) Snapshot() *Policy { return s.current.Load() }
func (s *Store) Apply(ctx context.Context, previous *Policy, next Policy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.private || previous == nil || previous != s.current.Load() {
		return command.ErrDenied
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	p, e := Save(s.state, *previous, next)
	if e == nil {
		s.current.Store(&p)
	}
	return e
}

// An active policy stays paused across a crash or a menu exit during private
// mode. The user can explicitly resume it from the access panel.
func (s *Store) Private(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.current.Load()
	if on && current.Active() {
		p := *current
		p.Paused = true
		next, e := Save(s.state, *current, p)
		if e != nil {
			return e
		}
		s.current.Store(&next)
	}
	s.private = on
	return nil
}
