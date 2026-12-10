package server

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// logger implementa core.Logger: escribe en stderr (journald lo toma, con la prioridad en el
// prefijo <N>) y manda la misma línea a Ingest con source "sentinel".
type logger struct {
	level  func() string
	ingest func([]core.LogLine)
	mu     sync.Mutex
}

var levelRank = map[string]int{"debug": 0, "info": 1, "warn": 2, "error": 3}

// Prioridades de syslog que entiende journald.
var levelPrio = map[string]int{"debug": 7, "info": 6, "warn": 4, "error": 3}

var underJournald = os.Getenv("JOURNAL_STREAM") != ""

func (l *logger) Log(level, module, msg string, kv ...any) {
	r, ok := levelRank[level]
	if !ok {
		level, r = "info", 1
	}
	if min, ok := levelRank[l.level()]; ok && r < min {
		return
	}
	var sb strings.Builder
	fields := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		k, v := fmt.Sprint(kv[i]), fmt.Sprint(kv[i+1])
		fields[k] = v
		fmt.Fprintf(&sb, " %s=%q", k, v)
	}
	l.mu.Lock()
	if underJournald {
		fmt.Fprintf(os.Stderr, "<%d>%s: %s%s\n", levelPrio[level], module, msg, sb.String())
	} else {
		fmt.Fprintf(os.Stderr, "%s %-5s %s: %s%s\n", time.Now().Format("2006-01-02 15:04:05"), level, module, msg, sb.String())
	}
	l.mu.Unlock()
	if l.ingest != nil {
		if len(fields) == 0 {
			fields = nil
		}
		l.ingest([]core.LogLine{{
			TS: time.Now().UnixMilli(), Host: "server", Source: "sentinel", Unit: module,
			Level: level, Msg: msg, Fields: fields,
		}})
	}
}
