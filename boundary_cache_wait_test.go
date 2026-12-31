package schedtest

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

// The first test owns the build, including the directory for its binary.
// A canceled waiter can leave independently. If the owner cancels, a
// remaining test must retry using its own directory and context.
func TestChildBuildCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache childCache
		key := childKey{sources: "a"}
		owner, cancelOwner := context.WithCancel(t.Context())
		defer cancelOwner()
		go func() {
			_, err := cache.load(owner, key, func() ([]byte, error) {
				<-owner.Done()
				return nil, owner.Err()
			})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("owner: %v", err)
			}
		}()
		synctest.Wait()

		waiter, cancelWaiter := context.WithCancel(t.Context())
		defer cancelWaiter()
		left := make(chan error, 1)
		go func() {
			_, err := cache.load(waiter, key, func() ([]byte, error) {
				t.Error("canceled waiter took over")
				return nil, context.Canceled
			})
			left <- err
		}()
		var attempts int
		retry := func() ([]byte, error) {
			attempts++
			if owner.Err() == nil {
				t.Error("two builds while owner active")
			}
			return []byte("new"), nil
		}
		for range 2 {
			go func() {
				code, err := cache.load(t.Context(), key, retry)
				if err != nil || string(code) != "new" {
					t.Errorf("retry: %s, %v", code, err)
				}
			}()
		}
		synctest.Wait()
		cancelWaiter()
		synctest.Wait()
		select {
		case err := <-left:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("waiter: %v", err)
			}
		default:
			t.Error("canceled waiter blocked until owner finished")
		}
		cancelOwner()
		synctest.Wait()
		if attempts != 1 {
			t.Errorf("got %d retries, want 1", attempts)
		}
	})
}
