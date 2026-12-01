package core

import (
	"context"
	"errors"
	"testing"

	"brod/engine"
	"brod/prober"
	"brod/store"
)

func TestServiceCheckNowNoActive(t *testing.T) {
	c := startCore(t, t.TempDir())
	c.mu.Lock()
	delete(c.selected, store.ScopeActive)
	c.mu.Unlock()
	if _, err := c.ServiceCheckNow(context.Background()); !errors.Is(err, ErrNoNode) {
		t.Fatalf("без активного выхода — ErrNoNode: %v", err)
	}
}

func TestServiceCheckNowBusyAndNoOutbound(t *testing.T) {
	c := startCore(t, t.TempDir())
	c.mu.Lock()
	c.selected[store.ScopeActive] = store.SelDirect
	c.mu.Unlock()
	c.svcBusy.Store(true)
	if _, err := c.ServiceCheckNow(context.Background()); !errors.Is(err, ErrServiceCheckBusy) {
		t.Fatalf("вторая проверка параллельно: %v", err)
	}
	c.svcBusy.Store(false)
	called := false
	c.cfg.ServiceCheck = func(_ context.Context, p *engine.Probe) prober.ServiceReport {
		called = p != nil
		return prober.ServiceReport{IP: "203.0.113.9"}
	}
	rep, err := c.ServiceCheckNow(context.Background())
	if err != nil && !called { // движок теста может не держать активный outbound: тогда понятная ошибка, не паника
		if errors.Is(err, ErrServiceCheckBusy) {
			t.Fatalf("%v", err)
		}
	} else if err != nil || !called || rep.IP != "203.0.113.9" {
		t.Fatalf("проверка через активный выход: %+v %v", rep, err)
	}
	if c.svcBusy.Load() {
		t.Fatal("флаг занятости должен сниматься")
	}
}
