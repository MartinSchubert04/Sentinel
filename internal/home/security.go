package home

import (
	"sort"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// SecurityFacts es core.Hooks.HomeSecurity: lo que le sirve a la sección Seguridad, todo de lo
// que ya está en memoria (no le pide nada nuevo a HA): la versión, el usuario del token, las
// entidades update.* y las integraciones que no arrancaron.
func (m *Module) SecurityFacts() core.HomeFacts {
	sum := m.Summary()
	st := sum.Status
	f := core.HomeFacts{
		Configured: st.Configured, Connected: st.State == "connected", Version: st.Version,
		Updates: []core.HomeUpdate{}, Failed: []core.HomeIntegration{},
	}
	if st.User != nil {
		f.UserName, f.IsAdmin, f.IsOwner = st.User.Name, st.User.IsAdmin, st.User.IsOwner
	}
	for _, b := range sum.Broken {
		f.Failed = append(f.Failed, core.HomeIntegration{Domain: b.Domain, Name: b.Name, Title: b.Title, State: b.State, Reason: b.Reason})
	}
	cfg := m.config()
	m.mu.RLock()
	for id, s := range m.states {
		if !strings.HasPrefix(id, "update.") {
			continue
		}
		e := m.entityLocked(&cfg, id, s, false)
		u := core.HomeUpdate{EntityID: id, Name: e.Name, On: s.S == "on"}
		u.Installed, _ = s.A["installed_version"].(string)
		u.Latest, _ = s.A["latest_version"].(string)
		if sk, _ := s.A["skipped_version"].(string); sk != "" && sk == u.Latest {
			u.Skipped = true
		}
		f.Updates = append(f.Updates, u)
	}
	m.mu.RUnlock()
	sort.Slice(f.Updates, func(i, j int) bool { return f.Updates[i].EntityID < f.Updates[j].EntityID })
	return f
}
