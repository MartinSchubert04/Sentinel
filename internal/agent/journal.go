package agent

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

const (
	maxLogsPerPush = 256      // líneas por push; si hay más, se adelanta el próximo push
	maxMsgBytes    = 8 << 10  // un mensaje más largo se corta
	maxLineBytes   = 64 << 10 // una línea de journalctl más larga se descarta
)

// logItem es una línea ya normalizada con el cursor de journald que la identifica.
type logItem struct {
	line   core.LogLine
	cursor string
}

// journalFields es lo que se le pide a journalctl (--output-fields): menos campos, menos
// trabajo para journalctl y para el parser. __CURSOR y __REALTIME_TIMESTAMP vienen siempre.
const journalFields = "MESSAGE,PRIORITY,_SYSTEMD_UNIT,_SYSTEMD_USER_UNIT,SYSLOG_IDENTIFIER,_PID,CONTAINER_NAME"

// parseJournalLine normaliza una línea de journalctl -o json.
func parseJournalLine(b []byte, host string) (logItem, bool) {
	var e struct {
		Message   json.RawMessage `json:"MESSAGE"`
		Priority  string          `json:"PRIORITY"`
		Unit      string          `json:"_SYSTEMD_UNIT"`
		UserUnit  string          `json:"_SYSTEMD_USER_UNIT"`
		Ident     string          `json:"SYSLOG_IDENTIFIER"`
		PID       string          `json:"_PID"`
		Container string          `json:"CONTAINER_NAME"`
		TS        string          `json:"__REALTIME_TIMESTAMP"`
		Cursor    string          `json:"__CURSOR"`
	}
	if json.Unmarshal(b, &e) != nil || e.Cursor == "" {
		return logItem{}, false
	}
	l := core.LogLine{Host: host, Source: "journald", Level: prioLevel(e.Priority), Msg: journalMessage(e.Message)}
	if us, err := strconv.ParseInt(e.TS, 10, 64); err == nil {
		l.TS = us / 1000
	}
	switch {
	case e.Container != "": // contenedor con el driver journald
		l.Unit, l.Source = e.Container, "docker"
	case e.UserUnit != "":
		l.Unit = e.UserUnit
	case e.Unit != "":
		l.Unit = e.Unit
	default:
		l.Unit = e.Ident
	}
	if e.PID != "" || e.Ident != "" {
		l.Fields = make(map[string]string, 2)
		if e.PID != "" {
			l.Fields["pid"] = e.PID
		}
		if e.Ident != "" {
			l.Fields["identifier"] = e.Ident
		}
	}
	return logItem{line: l, cursor: e.Cursor}, true
}

// journalMessage: MESSAGE es un string, o un arreglo de bytes si no es UTF-8 válido.
func journalMessage(raw json.RawMessage) string {
	var s string
	if len(raw) > 0 && raw[0] == '[' {
		var bs []byte
		var nums []int
		if json.Unmarshal(raw, &nums) == nil {
			bs = make([]byte, len(nums))
			for i, n := range nums {
				bs[i] = byte(n)
			}
		}
		s = strings.ToValidUTF8(string(bs), "�")
	} else if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	if len(s) > maxMsgBytes {
		s = strings.ToValidUTF8(s[:maxMsgBytes], "") + "…"
	}
	return s
}

// prioLevel pasa la prioridad de syslog (0..7) al nivel de core.LogLine.
func prioLevel(p string) string {
	switch p {
	case "0", "1", "2":
		return "crit"
	case "3":
		return "error"
	case "4":
		return "warn"
	case "5":
		return "notice"
	case "7":
		return "debug"
	}
	return "info"
}
