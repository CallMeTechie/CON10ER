package cloudproxy

import (
	"context"
	"sync"
)

// memImages is an Images in memory.
type memImages struct {
	mu   sync.Mutex
	refs map[string]bool
}

func (m *memImages) Allowed(_ context.Context, ref string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refs[ref], nil
}

func (m *memImages) Pulled(_ context.Context, ref, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refs == nil {
		m.refs = map[string]bool{}
	}
	m.refs[ref], m.refs[id] = true, true
	return nil
}
