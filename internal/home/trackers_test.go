package home

import (
	"testing"
	"time"
)

// home.trackers: solo con suscriptores, solo si cambió un device_tracker, y solo los que
// tienen IP o MAC.
func TestTrackersTopic(t *testing.T) {
	env := testEnv(t)
	m := New(env).(*Module)
	m.pubDelay = time.Millisecond
	m.mu.Lock()
	m.states["device_tracker.tele"] = haState{S: "home", LC: 1_765_000_000, A: map[string]any{
		"friendly_name": "Tele", "ip": "192.0.2.50", "mac": "02:00:00:00:00:50", "host_name": "tele-living",
		"source_type": "router", "connection": "host_5G", "otro": "no viaja"}}
	m.states["device_tracker.celu_gps"] = haState{S: "home", A: map[string]any{"friendly_name": "Celu", "source_type": "gps"}}
	m.states["sensor.temp"] = haState{S: "21", A: map[string]any{}}
	m.mu.Unlock()

	// Sin suscriptores no se publica nada.
	m.queuePublish([]string{"device_tracker.tele"})
	time.Sleep(20 * time.Millisecond)

	ch, unsub := env.Bus.Subscribe(TopicTrackers)
	defer unsub()
	select {
	case e := <-ch:
		t.Fatalf("se publicó sin nadie mirando: %+v", e)
	default:
	}
	// Un sensor no dispara el topic.
	m.queuePublish([]string{"sensor.temp"})
	time.Sleep(20 * time.Millisecond)
	select {
	case e := <-ch:
		t.Fatalf("se publicó por un sensor: %+v", e)
	default:
	}
	m.queuePublish([]string{"device_tracker.tele"})
	select {
	case e := <-ch:
		list := e.Data.([]Tracker)
		if len(list) != 1 {
			t.Fatalf("trackers = %+v", list)
		}
		tr := list[0]
		if tr.IP != "192.0.2.50" || tr.MAC != "02:00:00:00:00:50" || tr.HostName != "tele-living" || tr.Name != "Tele" ||
			tr.Attrs["connection"] != "host_5G" || tr.Attrs["otro"] != nil || tr.Changed != 1_765_000_000_000 {
			t.Errorf("tracker = %+v", tr)
		}
	case <-time.After(time.Second):
		t.Fatal("no se publicó home.trackers")
	}
}
