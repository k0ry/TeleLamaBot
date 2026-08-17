package modelstore

import (
	"strconv"
	"sync"
	"testing"
)

func TestStoreGetSetConcurrent(t *testing.T) {
	store := New()
	if _, ok := store.Get(1); ok {
		t.Fatal("new store unexpectedly contains a model")
	}

	var wg sync.WaitGroup
	for userID := int64(1); userID <= 100; userID++ {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			model := "model-" + strconv.FormatInt(id, 10)
			store.Set(id, model)
			if got, ok := store.Get(id); !ok || got != model {
				t.Errorf("Get(%d) = %q, %v", id, got, ok)
			}
		}(userID)
	}
	wg.Wait()
}
