package core

import "strings"

// Versiones de Sentinel: X.Y.Z (con o sin "v" adelante), solo números. Es lo único que el
// agente acepta del server para actualizarse (AgentResponse.Update) y lo único que lee el
// updater de Linux del archivo de pedido: nada de sufijos, rutas ni espacios.

// ParseSemver lee "X.Y.Z" o "vX.Y.Z" (cada parte de 1 a 6 cifras, sin ceros a la izquierda
// salvo el 0 solo). ok=false con cualquier otra cosa.
func ParseSemver(s string) (v [3]int, ok bool) {
	s = strings.TrimPrefix(s, "v")
	if len(s) == 0 || len(s) > 20 {
		return v, false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		if len(p) == 0 || len(p) > 6 || len(p) > 1 && p[0] == '0' {
			return v, false
		}
		n := 0
		for j := 0; j < len(p); j++ {
			c := p[j]
			if c < '0' || c > '9' {
				return v, false
			}
			n = n*10 + int(c-'0')
		}
		v[i] = n
	}
	return v, true
}

// CompareSemver compara dos versiones: -1, 0 o 1. Una versión inválida es menor que
// cualquier válida (y dos inválidas son iguales).
func CompareSemver(a, b string) int {
	va, oka := ParseSemver(a)
	vb, okb := ParseSemver(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	for i := range va {
		if va[i] != vb[i] {
			if va[i] < vb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// TrimV saca la "v" del principio y los espacios: "v1.2.3" → "1.2.3".
func TrimV(s string) string { return strings.TrimPrefix(strings.TrimSpace(s), "v") }
