// Package bydigest remembers values by content digest, in memory, within a
// byte bound its caller gives.
package bydigest

import (
	"container/list"
	"sync"
)

// Remembered holds values by key, in memory: a restart learns each one again.
// It holds at most its limit in bytes of what it remembers, as each Put
// counts them, and forgets the least recently used first. A nil Remembered
// remembers nothing.
type Remembered[V any] struct {
	mu    sync.Mutex
	limit int64
	held  int64
	order list.List
	byKey map[string]*list.Element
}

type entry[V any] struct {
	key   string
	value V
	bytes int64
}

// New answers an empty Remembered holding at most limit bytes.
func New[V any](limit int64) *Remembered[V] {
	return &Remembered[V]{limit: limit, byKey: map[string]*list.Element{}}
}

// Get answers the value under key and marks it used.
func (t *Remembered[V]) Get(key string) (V, bool) {
	var none V
	if t == nil {
		return none, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.byKey[key]
	if !ok {
		return none, false
	}
	t.order.MoveToFront(e)
	return e.Value.(*entry[V]).value, true
}

// Put remembers value under key as taking bytes. A value larger than the
// limit is not kept; a key already held keeps its value.
func (t *Remembered[V]) Put(key string, value V, bytes int64) {
	if t == nil || bytes > t.limit {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.byKey[key]; ok {
		t.order.MoveToFront(e)
		return
	}
	t.byKey[key] = t.order.PushFront(&entry[V]{key: key, value: value, bytes: bytes})
	t.held += bytes
	for t.held > t.limit {
		t.removeLocked(t.order.Back())
	}
}

// Forget drops the value under key.
func (t *Remembered[V]) Forget(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.byKey[key]; ok {
		t.removeLocked(e)
	}
}

// Held answers the bytes the table holds.
func (t *Remembered[V]) Held() int64 {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.held
}

func (t *Remembered[V]) removeLocked(e *list.Element) {
	old := e.Value.(*entry[V])
	t.order.Remove(e)
	delete(t.byKey, old.key)
	t.held -= old.bytes
}
