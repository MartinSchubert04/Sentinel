package agent

import (
	"bytes"
	"encoding/binary"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Logs de los contenedores de Docker con el driver json-file o local (el de fábrica): se le
// piden a Docker por su socket (GET /containers/{id}/logs?since=...) en cada push, solo
// mientras el server pide logs. Los contenedores con el driver journald ya entran por
// journalctl (con CONTAINER_NAME, fuente "docker"). En dockerlogs_linux.go está la parte que
// habla con el socket; acá, lo que se puede probar en cualquier sistema.

const (
	dockerTail     = 256  // líneas por contenedor y por pedido (si hubo más, se pierden las viejas)
	dockerQueueMax = 2048 // líneas esperando a mandarse; más se descartan
	dockerEvery    = 5 * time.Second
)

// parseDockerLogs separa la respuesta de /containers/{id}/logs?timestamps=1 en líneas. Sin
// TTY, Docker multiplexa stdout y stderr con un encabezado de 8 bytes por bloque (tipo de
// stream y largo); con TTY manda el texto tal cual. Llama a fn por cada línea con su hora
// (ns), si es de stderr y el mensaje.
func parseDockerLogs(body []byte, tty bool, fn func(ts int64, stderr bool, msg string)) {
	lines := func(b []byte, stderr bool) {
		for len(b) > 0 {
			i := bytes.IndexByte(b, '\n')
			var ln []byte
			if i < 0 {
				ln, b = b, nil
			} else {
				ln, b = b[:i], b[i+1:]
			}
			sp := bytes.IndexByte(ln, ' ')
			if sp < 0 {
				continue
			}
			t, err := time.Parse(time.RFC3339Nano, string(ln[:sp]))
			if err != nil {
				continue
			}
			msg := strings.TrimRight(string(ln[sp+1:]), "\r")
			if strings.TrimSpace(msg) == "" {
				continue
			}
			fn(t.UnixNano(), stderr, msg)
		}
	}
	if tty {
		lines(body, false)
		return
	}
	for len(body) >= 8 {
		kind := body[0]
		n := int(binary.BigEndian.Uint32(body[4:8]))
		body = body[8:]
		if n > len(body) {
			n = len(body)
		}
		lines(body[:n], kind == 2)
		body = body[n:]
	}
}

// dockerLine arma la línea normalizada de un contenedor.
func dockerLine(host, name, image string, ts int64, stderr bool, msg string) core.LogLine {
	if len(msg) > maxMsgBytes {
		msg = strings.ToValidUTF8(msg[:maxMsgBytes], "") + "…"
	}
	msg = strings.ToValidUTF8(msg, "�")
	l := core.LogLine{TS: ts / 1e6, Host: host, Source: "docker", Unit: name, Level: guessLevel(msg), Msg: msg,
		Fields: map[string]string{"image": image}}
	if stderr {
		l.Fields["stream"] = "stderr"
	}
	return l
}

// guessLevel busca el nivel al principio de un mensaje que no lo trae aparte: level=error,
// "level":"warn", [ERROR], WARNING, "Error: ..." o "TypeError: ..." al principio... Sin nada
// reconocible es info.
func guessLevel(msg string) string {
	head := msg[:min(len(msg), 160)]
	if errorHead(head) {
		return "error"
	}
	low := strings.ToLower(head)
	for _, key := range []string{"level=", `"level":"`, "lvl=", `"severity":"`, "level: "} {
		if i := strings.Index(low, key); i >= 0 {
			w := word(low[i+len(key):])
			if lv := levelWord(w); lv != "" {
				return lv
			}
		}
	}
	// Palabras sueltas en mayúsculas (o entre corchetes en minúsculas), la primera que aparezca.
	for i := 0; i < len(head); i++ {
		if i > 0 && isAlpha(head[i-1]) {
			continue
		}
		w := word(head[i:])
		if len(w) < 3 {
			continue
		}
		upper := w == strings.ToUpper(w)
		bracket := i > 0 && head[i-1] == '[' && i+len(w) < len(head) && head[i+len(w)] == ']'
		if upper || bracket {
			if lv := levelWord(strings.ToLower(w)); lv != "" {
				return lv
			}
		}
		i += len(w)
	}
	return "info"
}

// errorHead: el mensaje empieza con "Error:", "TypeError:", "Uncaught Error:" o
// "AlgoException:" (como imprimen Node y Java un error sin logger).
func errorHead(s string) bool {
	s = strings.TrimPrefix(strings.TrimLeft(s, " \t"), "Uncaught ")
	w := word(s)
	return len(w) < len(s) && s[len(w)] == ':' && (strings.HasSuffix(w, "Error") || strings.HasSuffix(w, "Exception"))
}

func word(s string) string {
	n := 0
	for n < len(s) && isAlpha(s[n]) {
		n++
	}
	return s[:n]
}

func isAlpha(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func levelWord(w string) string {
	switch w {
	case "crit", "critical", "fatal", "panic", "emerg", "alert":
		return "crit"
	case "error", "err", "eror":
		return "error"
	case "warn", "warning", "wrn":
		return "warn"
	case "notice":
		return "notice"
	case "info", "inf":
		return "info"
	case "debug", "trace", "dbg":
		return "debug"
	}
	return ""
}
