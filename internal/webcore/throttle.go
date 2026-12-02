package webcore

import (
	"sync"
	"time"
)

// Throttle bloquea unha clave (p. ex. un nome de usuario) durante lockFor
// tras maxFails intentos fallidos seguidos.
type Throttle struct {
	maxFails int
	lockFor  time.Duration
	now      func() time.Time

	mu sync.Mutex
	m  map[string]*fails
}

type fails struct {
	n           int
	lockedUntil time.Time
}

func NewThrottle(maxFails int, lockFor time.Duration, now func() time.Time) *Throttle {
	return &Throttle{maxFails: maxFails, lockFor: lockFor, now: now, m: map[string]*fails{}}
}

func (t *Throttle) Locked(key string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	f := t.m[key]
	return f != nil && t.now().Before(f.lockedUntil)
}

func (t *Throttle) Failed(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for k, f := range t.m { // limpeza: sen fallos recentes nin bloqueo
		if f.n == 0 && now.After(f.lockedUntil) {
			delete(t.m, k)
		}
	}
	f := t.m[key]
	if f == nil {
		f = &fails{}
		t.m[key] = f
	}
	f.n++
	if f.n >= t.maxFails {
		f.n = 0
		f.lockedUntil = now.Add(t.lockFor)
	}
}

// Reset esquece os fallos da clave (tras entrar ben).
func (t *Throttle) Reset(key string) {
	t.mu.Lock()
	delete(t.m, key)
	t.mu.Unlock()
}
