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

func TestParseSemver(t *testing.T) {
	ok := map[string][3]int{"1.2.3": {1, 2, 3}, "v1.2.3": {1, 2, 3}, "0.0.0": {0, 0, 0}, "10.20.300": {10, 20, 300}}
	for s, want := range ok {
		if v, valid := ParseSemver(s); !valid || v != want {
			t.Errorf("ParseSemver(%q) = %v %v, esperaba %v", s, v, valid, want)
		}
	}
	for _, s := range []string{"", "v", "1.2", "1.2.3.4", "1.2.3-rc1", "1.2.x", " 1.2.3", "1.2.3\n", "01.2.3",
		"1..3", "1.2.3; rm -rf /", "../1.2.3", "1.2.3 --force", "1234567.0.0", "+1.2.3", "-1.2.3", "vv1.2.3"} {
		if _, valid := ParseSemver(s); valid {
			t.Errorf("ParseSemver(%q) no tendría que valer", s)
		}
	}
	cases := []struct {
		a, b string
		want int
	}{{"1.2.3", "1.2.3", 0}, {"v1.2.3", "1.2.3", 0}, {"1.2.3", "1.2.10", -1}, {"1.10.0", "1.9.9", 1}, {"2.0.0", "1.99.99", 1}, {"basura", "0.0.1", -1}}
	for _, c := range cases {
		if got := CompareSemver(c.a, c.b); got != c.want {
			t.Errorf("CompareSemver(%q, %q) = %d, esperaba %d", c.a, c.b, got, c.want)
		}
	}
}

// AgentVersion es una versión de Sentinel que ya salió: válida y nunca más nueva que Version.
func TestAgentVersion(t *testing.T) {
	if _, ok := ParseSemver(AgentVersion); !ok {
		t.Fatalf("AgentVersion %q no es X.Y.Z", AgentVersion)
	}
	if CompareSemver(AgentVersion, Version) > 0 {
		t.Fatalf("AgentVersion %s es más nueva que Version %s", AgentVersion, Version)
	}
}
