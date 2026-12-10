package store

import (
	"encoding/json"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Ayudas para leer settings desde un módulo. El servidor ya devuelve el Default del Field
// cuando el valor no se cargó; def es el último recurso (setting sin Field o valor roto).

func Float(s *core.Store, key string, def float64) float64 {
	var v float64
	if decode(s, key, &v) {
		return v
	}
	return def
}

func Int(s *core.Store, key string, def int) int { return int(Float(s, key, float64(def))) }

func Bool(s *core.Store, key string, def bool) bool {
	var v bool
	if decode(s, key, &v) {
		return v
	}
	return def
}

func String(s *core.Store, key, def string) string {
	var v string
	if decode(s, key, &v) {
		return v
	}
	return def
}

func List(s *core.Store, key string) []string {
	var v []string
	decode(s, key, &v)
	return v
}

// Duration lee un setting de Type "duration", que se guarda en segundos.
func Duration(s *core.Store, key string, def time.Duration) time.Duration {
	if f := Float(s, key, -1); f > 0 {
		return time.Duration(f * float64(time.Second))
	}
	return def
}

func decode(s *core.Store, key string, v any) bool {
	if s == nil || s.Get == nil {
		return false
	}
	raw, ok := s.Get(key)
	return ok && json.Unmarshal(raw, v) == nil
}

// Put guarda un valor cualquiera como JSON.
func Put(s *core.Store, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.Set(key, raw)
}
