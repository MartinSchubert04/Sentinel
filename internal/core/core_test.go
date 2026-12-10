package core

import "testing"

func TestSubscribersPorTopic(t *testing.T) {
	b := NewBus()
	_, u1 := b.Subscribe("hosts.detail.hub2")
	defer u1()
	_, u2 := b.Subscribe() // sin topics: recibe todo, pero no hace medir caro a nadie
	defer u2()
	if n := b.Subscribers("hosts.detail.hub"); n != 0 {
		t.Errorf("hosts.detail.hub: %d suscriptores, esperaba 0", n)
	}
	if n := b.Subscribers("hosts.detail.hub2"); n != 1 {
		t.Errorf("hosts.detail.hub2: %d, esperaba 1", n)
	}
	_, u3 := b.Subscribe("hosts.detail.")
	defer u3()
	_, u4 := b.Subscribe("hosts.detail")
	defer u4()
	_, u5 := b.Subscribe("hosts.det")
	defer u5()
	if n := b.Subscribers("hosts.detail.hub"); n != 2 {
		t.Errorf("con prefijos hosts.detail. y hosts.detail: %d, esperaba 2", n)
	}
}

func TestPublishLimiteDeSegmento(t *testing.T) {
	b := NewBus()
	ch, unsub := b.Subscribe("hosts.live.hub")
	defer unsub()
	b.Publish("hosts.live.hub2", 1)
	b.Publish("hosts.live.hub", 2)
	if e := <-ch; e.Topic != "hosts.live.hub" {
		t.Errorf("llegó %s", e.Topic)
	}
	if len(ch) != 0 {
		t.Error("llegó un evento de otro equipo")
	}
	all, unsub2 := b.Subscribe()
	defer unsub2()
	if len(all) != 2 {
		t.Errorf("sin topics: %d eventos al suscribirse, esperaba los 2 últimos", len(all))
	}
}
