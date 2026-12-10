package home

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// Lo que Home Assistant manda, tal cual lo necesitamos.

// haState es el estado de una entidad. lc y lu son epoch en segundos (con fracción).
type haState struct {
	S  string         `json:"s"`
	A  map[string]any `json:"a"`
	LC float64        `json:"lc"`
	LU float64        `json:"lu"`
}

// compressedDiff es el cambio de una entidad en subscribe_entities: "+" lo que cambia
// (s, a con los atributos nuevos o cambiados, lc, lu) y "-" los atributos que se fueron.
type compressedDiff struct {
	Add *struct {
		S  *string         `json:"s"`
		A  map[string]any  `json:"a"`
		LC *float64        `json:"lc"`
		LU *float64        `json:"lu"`
		C  json.RawMessage `json:"c"`
	} `json:"+"`
	Rem *struct {
		A []string `json:"a"`
	} `json:"-"`
}

// entitiesEvent es un evento de subscribe_entities: a = altas (estado completo comprimido),
// c = cambios, r = bajas.
type entitiesEvent struct {
	A map[string]haState        `json:"a"`
	C map[string]compressedDiff `json:"c"`
	R []string                  `json:"r"`
}

// fullState es el formato largo (get_states y el evento state_changed).
type fullState struct {
	EntityID    string         `json:"entity_id"`
	State       string         `json:"state"`
	Attributes  map[string]any `json:"attributes"`
	LastChanged string         `json:"last_changed"`
	LastUpdated string         `json:"last_updated"`
}

type stateChangedEvent struct {
	EventType string `json:"event_type"`
	Data      struct {
		EntityID string     `json:"entity_id"`
		NewState *fullState `json:"new_state"`
	} `json:"data"`
}

type regArea struct {
	AreaID  string  `json:"area_id"`
	Name    string  `json:"name"`
	FloorID *string `json:"floor_id"`
	Icon    *string `json:"icon"`
}

type regDevice struct {
	ID            string   `json:"id"`
	Name          *string  `json:"name"`
	NameByUser    *string  `json:"name_by_user"`
	Manufacturer  *string  `json:"manufacturer"`
	Model         *string  `json:"model"`
	AreaID        *string  `json:"area_id"`
	ConfigEntries []string `json:"config_entries"`
	PrimaryEntry  *string  `json:"primary_config_entry"`
	EntryType     *string  `json:"entry_type"`
	DisabledBy    *string  `json:"disabled_by"`
	ViaDeviceID   *string  `json:"via_device_id"`
	SWVersion     *string  `json:"sw_version"`
}

type regEntity struct {
	EntityID       string  `json:"entity_id"`
	Name           *string `json:"name"`
	OriginalName   *string `json:"original_name"`
	Platform       string  `json:"platform"`
	DeviceID       *string `json:"device_id"`
	AreaID         *string `json:"area_id"`
	ConfigEntryID  *string `json:"config_entry_id"`
	EntityCategory *string `json:"entity_category"`
	HiddenBy       *string `json:"hidden_by"`
	DisabledBy     *string `json:"disabled_by"`
}

type configEntry struct {
	EntryID    string  `json:"entry_id"`
	Domain     string  `json:"domain"`
	Title      string  `json:"title"`
	State      string  `json:"state"`
	Reason     *string `json:"reason"`
	DisabledBy *string `json:"disabled_by"`
}

type manifest struct {
	Domain string `json:"domain"`
	Name   string `json:"name"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ---------- lo que sale por la API ----------

// Entity es una entidad como la ve la UI.
type Entity struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Domain      string         `json:"domain"`
	State       string         `json:"state"`
	Num         *float64       `json:"num,omitempty"` // el estado como número, si lo es
	Unit        string         `json:"unit,omitempty"`
	DeviceClass string         `json:"device_class,omitempty"`
	StateClass  string         `json:"state_class,omitempty"`
	Category    string         `json:"category,omitempty"` // config | diagnostic
	AreaID      string         `json:"area_id,omitempty"`
	DeviceID    string         `json:"device_id,omitempty"`
	Integration string         `json:"integration,omitempty"`
	LastChanged int64          `json:"last_changed"` // epoch en ms
	LastUpdated int64          `json:"last_updated"` // epoch en ms
	Tracked     bool           `json:"tracked,omitempty"`
	Hidden      bool           `json:"hidden,omitempty"`
	Attributes  map[string]any `json:"attributes,omitempty"` // solo en /entity/{id} y home.entity.<id>
}

// Area es un área de HA con lo que tiene adentro.
type Area struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Floor    string `json:"floor,omitempty"`
	Devices  int    `json:"devices"`
	Entities int    `json:"entities"`
}

// Device es un dispositivo de HA.
type Device struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Model        string `json:"model,omitempty"`
	AreaID       string `json:"area_id,omitempty"`
	Integration  string `json:"integration,omitempty"`
	Service      bool   `json:"service,omitempty"` // entry_type service (sol, clima, backup...)
	Entities     int    `json:"entities"`
	Unavailable  int    `json:"unavailable"`
}

func domainOf(id string) string {
	d, _, _ := strings.Cut(id, ".")
	return d
}

func attrStr(a map[string]any, k string) string {
	if s, ok := a[k].(string); ok {
		return s
	}
	return ""
}

// parseNum devuelve el estado como número si lo es (y es finito).
func parseNum(s string) (float64, bool) {
	if s == "" || s == "unknown" || s == "unavailable" {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func ms(sec float64) int64 { return int64(math.Round(sec * 1000)) }

// applyDiff aplica un cambio comprimido sobre el estado anterior (como hace el frontend de HA).
func applyDiff(old haState, d compressedDiff) haState {
	n := haState{S: old.S, LC: old.LC, LU: old.LU, A: map[string]any{}}
	for k, v := range old.A {
		n.A[k] = v
	}
	if d.Add != nil {
		if d.Add.S != nil {
			n.S = *d.Add.S
		}
		if d.Add.LC != nil {
			n.LC, n.LU = *d.Add.LC, *d.Add.LC
		} else if d.Add.LU != nil {
			n.LU = *d.Add.LU
		}
		for k, v := range d.Add.A {
			n.A[k] = v
		}
	}
	if d.Rem != nil {
		for _, k := range d.Rem.A {
			delete(n.A, k)
		}
	}
	return n
}

// fromFull pasa el formato largo al comprimido.
func fromFull(f *fullState) haState {
	s := haState{S: f.State, A: f.Attributes}
	s.LC = isoSec(f.LastChanged)
	s.LU = isoSec(f.LastUpdated)
	if s.LU == 0 {
		s.LU = s.LC
	}
	return s
}
