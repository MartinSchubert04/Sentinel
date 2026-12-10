package agent

import (
	"encoding/json"
	"math"
	"strconv"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// appendPayload escribe el JSON del push en b. El resumen (lo de cada tick) se escribe a mano
// sobre un buffer reutilizado: sin reflexión ni asignaciones. El detalle y los logs, que son
// ocasionales, van con encoding/json. TestEncodeMatchesStd verifica que el resultado sea el
// mismo que el de encoding/json (y falla si se agrega un campo a HostMetrics sin sumarlo acá).
func appendPayload(b []byte, p *core.AgentPayload) ([]byte, error) {
	b = append(b, `{"id":`...)
	b = appendString(b, p.ID)
	b = append(b, `,"hostname":`...)
	b = appendString(b, p.Hostname)
	b = append(b, `,"os":`...)
	b = appendString(b, p.OS)
	b = append(b, `,"arch":`...)
	b = appendString(b, p.Arch)
	b = append(b, `,"version":`...)
	b = appendString(b, p.Version)
	b = append(b, `,"ts":`...)
	b = strconv.AppendInt(b, p.TS, 10)
	b = append(b, `,"metrics":`...)
	b = appendMetrics(b, &p.Metrics)
	if p.Detail != nil {
		j, err := json.Marshal(p.Detail)
		if err != nil {
			return b, err
		}
		b = append(append(b, `,"detail":`...), j...)
	}
	if p.Security != nil {
		j, err := json.Marshal(p.Security)
		if err != nil {
			return b, err
		}
		b = append(append(b, `,"security":`...), j...)
	}
	if len(p.Logs) > 0 {
		j, err := json.Marshal(p.Logs)
		if err != nil {
			return b, err
		}
		b = append(append(b, `,"logs":`...), j...)
	}
	if p.SelfUpdate != nil {
		b = append(b, `,"self_update":`...)
		b = strconv.AppendBool(b, *p.SelfUpdate)
	}
	if p.UpdateError != "" {
		b = append(b, `,"update_error":`...)
		b = appendString(b, p.UpdateError)
	}
	return append(b, '}'), nil
}

func appendMetrics(b []byte, m *core.HostMetrics) []byte {
	b = append(b, `{"cpu":`...)
	b = appendFloat(b, m.CPU)
	b = append(b, `,"load1":`...)
	b = appendFloat(b, m.Load1)
	b = append(b, `,"ram_used":`...)
	b = strconv.AppendUint(b, m.RAMUsed, 10)
	b = append(b, `,"ram_total":`...)
	b = strconv.AppendUint(b, m.RAMTotal, 10)
	b = append(b, `,"swap_used":`...)
	b = strconv.AppendUint(b, m.SwapUsed, 10)
	b = append(b, `,"swap_total":`...)
	b = strconv.AppendUint(b, m.SwapTotal, 10)
	if m.TempC != nil {
		b = append(b, `,"temp_c":`...)
		b = appendFloat(b, *m.TempC)
	}
	b = append(b, `,"net_rx":`...)
	b = appendFloat(b, m.NetRX)
	b = append(b, `,"net_tx":`...)
	b = appendFloat(b, m.NetTX)
	b = append(b, `,"disk_used":`...)
	b = strconv.AppendUint(b, m.DiskUsed, 10)
	b = append(b, `,"disk_total":`...)
	b = strconv.AppendUint(b, m.DiskTotal, 10)
	b = append(b, `,"uptime":`...)
	b = strconv.AppendInt(b, m.Uptime, 10)
	if m.CPUW != nil {
		b = append(b, `,"cpu_w":`...)
		b = appendFloat(b, *m.CPUW)
	}
	if g := m.GPU; g != nil {
		b = append(b, `,"gpu":{"name":`...)
		b = appendString(b, g.Name)
		b = append(b, `,"util":`...)
		b = appendFloat(b, g.Util)
		b = append(b, `,"temp_c":`...)
		b = appendFloat(b, g.TempC)
		b = append(b, `,"mem_used":`...)
		b = strconv.AppendUint(b, g.MemUsed, 10)
		b = append(b, `,"mem_total":`...)
		b = strconv.AppendUint(b, g.MemTotal, 10)
		b = append(b, `,"power_w":`...)
		b = appendFloat(b, g.PowerW)
		if g.FanPct != nil {
			b = append(b, `,"fan_pct":`...)
			b = appendFloat(b, *g.FanPct)
		}
		b = append(b, '}')
	}
	b = append(b, `,"containers":`...)
	b = strconv.AppendInt(b, int64(m.Containers), 10)
	if m.FanRPM != nil {
		b = append(b, `,"fan_rpm":`...)
		b = appendFloat(b, *m.FanRPM)
	}
	return append(b, '}')
}

// appendFloat escribe con hasta 2 decimales (lo que se muestra), sin NaN ni infinitos, que
// no son JSON válido.
func appendFloat(b []byte, v float64) []byte {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return append(b, '0')
	}
	return strconv.AppendFloat(b, math.Round(v*100)/100, 'f', -1, 64)
}

// appendString escribe un string JSON. Supone UTF-8 válido (hostname, id, versión).
func appendString(b []byte, s string) []byte {
	const hex = "0123456789abcdef"
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c < 0x20:
			b = append(b, '\\', 'u', '0', '0', hex[c>>4], hex[c&0xf])
		default:
			b = append(b, c)
		}
	}
	return append(b, '"')
}

// decodeResponse lee la respuesta del server.
func decodeResponse(body []byte) (core.AgentResponse, error) {
	var r core.AgentResponse
	err := json.Unmarshal(body, &r)
	return r, err
}
