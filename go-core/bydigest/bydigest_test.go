package bydigest

import (
	"fmt"
	"testing"
)

// The table keeps its bytes within the limit, forgets the least recently
// used first, and keeps nothing larger than the limit.
func TestRememberedForgetsLeastRecentlyUsedWithinItsBytes(t *testing.T) {
	table := New[int](300)
	for i := range 4 {
		table.Put(fmt.Sprint(i), i, 100)
		table.Get("0")
	}
	if _, ok := table.Get("1"); ok || table.Held() > 300 {
		t.Fatalf("held %d bytes; the least recently used list stayed", table.Held())
	}
	if v, ok := table.Get("0"); !ok || v != 0 {
		t.Fatalf("the most used value went: %v %v", v, ok)
	}
	table.Put("big", 9, 301)
	if _, ok := table.Get("big"); ok {
		t.Fatal("a value past the limit was kept")
	}
	table.Forget("0")
	if _, ok := table.Get("0"); ok || table.Held() != 200 {
		t.Fatalf("after forgetting: held %d", table.Held())
	}
}
