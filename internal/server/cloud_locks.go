package server

import (
	"context"
	"sync"
)

// keyLocks are locks by name, so that a slow host or customer holds up
// nobody else. The zero value is ready.
type keyLocks struct {
	mu sync.Mutex
	m  map[string]*keyLock
}

type keyLock struct {
	free chan struct{} // holds one token while nobody has the lock
	refs int
}

func (k *keyLocks) ref(key string) *keyLock {
	k.mu.Lock()
	defer k.mu.Unlock()
	l := k.m[key]
	if l == nil {
		l = &keyLock{free: make(chan struct{}, 1)}
		l.free <- struct{}{}
		if k.m == nil {
			k.m = map[string]*keyLock{}
		}
		k.m[key] = l
	}
	l.refs++
	return l
}

func (k *keyLocks) unref(key string, l *keyLock) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if l.refs--; l.refs == 0 {
		delete(k.m, key)
	}
}

func (k *keyLocks) unlocker(key string, l *keyLock) func() {
	return sync.OnceFunc(func() {
		l.free <- struct{}{}
		k.unref(key, l)
	})
}

// lock waits for the lock until ctx ends; call the returned function to give
// it back.
func (k *keyLocks) lock(ctx context.Context, key string) (func(), error) {
	l := k.ref(key)
	select {
	case <-l.free:
		return k.unlocker(key, l), nil
	case <-ctx.Done():
		k.unref(key, l)
		return nil, ctx.Err()
	}
}

// try takes the lock if nobody has it.
func (k *keyLocks) try(key string) (func(), bool) {
	l := k.ref(key)
	select {
	case <-l.free:
		return k.unlocker(key, l), true
	default:
		k.unref(key, l)
		return nil, false
	}
}
