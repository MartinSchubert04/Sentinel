package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// logTail sigue el Event Log de Windows (canales System y Application, nivel advertencia o
// más) solo mientras el server pide logs, con la API de wevtapi.dll: una suscripción por
// canal (EvtSubscribe en modo "pull": Windows avisa por un evento y se leen con EvtNext).
//
// Como con journald: el lector se bloquea si el canal de Go está lleno (no se acumula), y el
// agente recuerda el último registro (EventRecordID) que el server aceptó de cada canal. Al
// volver a arrancar sigue desde ahí con un bookmark (EvtSubscribeStartAfterBookmark). El
// marcador se guarda en disco como mucho cada 5 minutos y al cortar; si es de hace más de un
// día, o no hay, se arranca con lo de la última hora.
//
// Cada línea: source "eventlog", unit = proveedor ("Service Control Manager"), el mensaje
// formateado con los textos del proveedor (en el idioma del sistema) y en fields el canal, el
// id del evento y el pid.
type logTail struct {
	host      string
	stateFile string

	marks   map[string]uint64 // canal → último registro aceptado por el server
	saved   string            // lo que está en disco
	savedAt time.Time
	pending map[string]uint64 // lo entregado al loop y sin confirmar

	on     bool
	ch     chan evItem
	notify chan struct{}
	stopEv windows.Handle
	exited chan struct{}
}

type evItem struct {
	line    core.LogLine
	channel string
	rec     uint64
}

// eventChannels son los canales que se leen.
var eventChannels = []string{"System", "Application"}

const (
	eventLevels   = "(Level=1 or Level=2 or Level=3)" // crítico, error, advertencia
	firstStartAge = 3600000                           // ms: sin marcador, lo de la última hora
)

var (
	wevtapi                     = windows.NewLazySystemDLL("wevtapi.dll")
	procEvtSubscribe            = wevtapi.NewProc("EvtSubscribe")
	procEvtNext                 = wevtapi.NewProc("EvtNext")
	procEvtClose                = wevtapi.NewProc("EvtClose")
	procEvtCreateBookmark       = wevtapi.NewProc("EvtCreateBookmark")
	procEvtCreateRenderContext  = wevtapi.NewProc("EvtCreateRenderContext")
	procEvtRender               = wevtapi.NewProc("EvtRender")
	procEvtFormatMessage        = wevtapi.NewProc("EvtFormatMessage")
	procEvtOpenPublisherMetadat = wevtapi.NewProc("EvtOpenPublisherMetadata")
)

func newLogTail(host string) *logTail {
	t := &logTail{host: host, notify: make(chan struct{}, 1), marks: map[string]uint64{}, pending: map[string]uint64{}}
	if dir := stateDir(); dir != "" {
		t.stateFile = filepath.Join(dir, "eventlog.marks")
		if st, err := os.Stat(t.stateFile); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
			b, _ := os.ReadFile(t.stateFile)
			t.marks = parseMarks(string(b))
			t.saved, t.savedAt = formatMarks(t.marks), time.Now()
		}
	}
	return t
}

// parseMarks lee "System 123\nApplication 456".
func parseMarks(s string) map[string]uint64 {
	out := map[string]uint64{}
	for _, l := range strings.Split(s, "\n") {
		ch, n, ok := strings.Cut(strings.TrimSpace(l), " ")
		if v, err := strconv.ParseUint(n, 10, 64); ok && err == nil && ch != "" {
			out[ch] = v
		}
	}
	return out
}

func formatMarks(m map[string]uint64) string {
	var sb strings.Builder
	for _, ch := range eventChannels {
		if v, ok := m[ch]; ok {
			fmt.Fprintf(&sb, "%s %d\n", ch, v)
		}
	}
	return sb.String()
}

func (t *logTail) running() bool {
	if !t.on {
		return false
	}
	select {
	case <-t.exited:
		return false
	default:
		return true
	}
}

func (t *logTail) full() <-chan struct{} { return t.notify }

// eventQuery es la consulta XPath de un canal: los niveles y, sin marcador, la última hora.
func eventQuery(fresh bool) string {
	if fresh {
		return "*[System[" + eventLevels + " and TimeCreated[timediff(@SystemTime) <= " + strconv.Itoa(firstStartAge) + "]]]"
	}
	return "*[System[" + eventLevels + "]]"
}

func (t *logTail) start() error {
	if t.on {
		return nil
	}
	if err := wevtapi.Load(); err != nil {
		return fmt.Errorf("Event Log: %w", err)
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	var subs []eventSub
	closeAll := func() {
		for _, s := range subs {
			s.close()
		}
		windows.CloseHandle(stop)
	}
	for _, ch := range eventChannels {
		s, err := subscribe(ch, t.marks[ch])
		if err != nil {
			closeAll()
			return fmt.Errorf("Event Log %s: %w", ch, err)
		}
		subs = append(subs, s)
	}
	t.on, t.stopEv = true, stop
	t.ch = make(chan evItem, maxLogsPerPush)
	t.exited = make(chan struct{})
	go t.read(subs, stop, t.ch, t.exited)
	return nil
}

type eventSub struct {
	channel string
	h       uintptr        // EVT_HANDLE de la suscripción
	signal  windows.Handle // lo marca Windows cuando hay eventos nuevos
}

func (s eventSub) close() {
	if s.h != 0 {
		procEvtClose.Call(s.h)
	}
	windows.CloseHandle(s.signal)
}

// subscribe abre la suscripción de un canal desde el registro after (0 = la última hora).
func subscribe(channel string, after uint64) (eventSub, error) {
	sig, err := windows.CreateEvent(nil, 1, 1, nil) // manual, arranca marcado: se lee enseguida
	if err != nil {
		return eventSub{}, err
	}
	s := eventSub{channel: channel, signal: sig}
	path, _ := windows.UTF16PtrFromString(channel)
	const (
		startAtOldest     = 2
		startAfterBookmrk = 3
	)
	flags, bookmark := uintptr(startAtOldest), uintptr(0)
	if after > 0 {
		xml, _ := windows.UTF16PtrFromString(fmt.Sprintf("<BookmarkList><Bookmark Channel='%s' RecordId='%d' IsCurrent='true'/></BookmarkList>", channel, after))
		if bookmark, _, _ = procEvtCreateBookmark.Call(uintptr(unsafe.Pointer(xml))); bookmark != 0 {
			flags = startAfterBookmrk
			defer procEvtClose.Call(bookmark)
		}
	}
	query, _ := windows.UTF16PtrFromString(eventQuery(flags == startAtOldest))
	h, _, e := procEvtSubscribe.Call(0, uintptr(sig), uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(query)), bookmark, 0, 0, flags)
	if h == 0 {
		windows.CloseHandle(sig)
		return eventSub{}, e
	}
	s.h = h
	return s, nil
}

// read espera los avisos de las suscripciones y manda los eventos por ch hasta stop.
func (t *logTail) read(subs []eventSub, stop windows.Handle, ch chan<- evItem, exited chan<- struct{}) {
	r := newEventRenderer()
	defer func() {
		r.close()
		for _, s := range subs {
			s.close()
		}
		windows.CloseHandle(stop)
		close(exited)
	}()
	waits := make([]windows.Handle, 0, len(subs)+1)
	for _, s := range subs {
		waits = append(waits, s.signal)
	}
	waits = append(waits, stop)
	var batch [32]uintptr
	for {
		i, err := windows.WaitForMultipleObjects(waits, false, windows.INFINITE)
		if err != nil || int(i) >= len(subs) {
			return // stop o error
		}
		s := subs[i]
		windows.ResetEvent(s.signal) // antes de leer: lo que llegue mientras tanto lo vuelve a marcar
		for {
			var n uint32
			ok, _, _ := procEvtNext.Call(s.h, uintptr(len(batch)), uintptr(unsafe.Pointer(&batch[0])), 0, 0, uintptr(unsafe.Pointer(&n)))
			if ok == 0 || n == 0 {
				break // ERROR_NO_MORE_ITEMS (o la suscripción se cortó)
			}
			for k := 0; k < int(n); k++ {
				it, ok := r.render(batch[k], t.host)
				procEvtClose.Call(batch[k])
				if !ok {
					continue
				}
				if it.channel == "" {
					it.channel = s.channel
				}
				if w, _ := windows.WaitForSingleObject(stop, 0); w == windows.WAIT_OBJECT_0 {
					for _, h := range batch[k+1 : n] {
						procEvtClose.Call(h)
					}
					return
				}
				ch <- it // si el canal está lleno espera: stop() lo vacía antes de esperar el fin
				if len(ch) >= cap(ch)*3/4 {
					select {
					case t.notify <- struct{}{}:
					default:
					}
				}
			}
		}
	}
}

// stop corta la lectura. Lo leído y no confirmado se descarta: se vuelve a leer desde el
// marcador la próxima vez.
func (t *logTail) stop() {
	if !t.on {
		return
	}
	windows.SetEvent(t.stopEv)
	for done := false; !done; { // el lector puede estar esperando lugar en el canal
		select {
		case <-t.ch:
		case <-t.exited:
			done = true
		}
	}
	t.on, t.ch = false, nil
	clear(t.pending)
	t.save(true)
}

func (t *logTail) drain(dst []core.LogLine, max int) []core.LogLine {
	for len(dst) < max {
		select {
		case it := <-t.ch:
			dst = append(dst, it.line)
			t.pending[it.channel] = it.rec
		default:
			return dst
		}
	}
	return dst
}

func (t *logTail) commit() {
	if len(t.pending) > 0 {
		for ch, rec := range t.pending {
			t.marks[ch] = rec
		}
		clear(t.pending)
		t.save(false)
	}
}

func (t *logTail) save(force bool) {
	cur := formatMarks(t.marks)
	if t.stateFile == "" || cur == t.saved || (!force && time.Since(t.savedAt) < 5*time.Minute) {
		return
	}
	tmp := t.stateFile + ".tmp"
	if os.WriteFile(tmp, []byte(cur), 0o600) == nil && os.Rename(tmp, t.stateFile) == nil {
		t.saved, t.savedAt = cur, time.Now()
	}
}

// ---------- render ----------

// eventRenderer pasa un evento a core.LogLine. Lo usa solo la goroutine lectora.
type eventRenderer struct {
	ctx  uintptr            // contexto de render de las propiedades de System
	pubs map[string]uintptr // metadatos de cada proveedor (para el texto del mensaje)
	vals []uint64           // EVT_VARIANT[] (alineado a 8)
	msg  []uint16
}

func newEventRenderer() *eventRenderer {
	ctx, _, _ := procEvtCreateRenderContext.Call(0, 0, 1) // EvtRenderContextSystem
	return &eventRenderer{ctx: ctx, pubs: map[string]uintptr{}, vals: make([]uint64, 64), msg: make([]uint16, 1024)}
}

func (r *eventRenderer) close() {
	for _, h := range r.pubs {
		if h != 0 {
			procEvtClose.Call(h)
		}
	}
	if r.ctx != 0 {
		procEvtClose.Call(r.ctx)
	}
}

// Índices de EVT_SYSTEM_PROPERTY_ID.
const (
	sysProvider = 0
	sysEventID  = 2
	sysLevel    = 4
	sysTime     = 8
	sysRecordID = 9
	sysPID      = 12
	sysChannel  = 14
)

func (r *eventRenderer) render(ev uintptr, host string) (evItem, bool) {
	if r.ctx == 0 {
		return evItem{}, false
	}
	var used, count uint32
	for {
		ok, _, e := procEvtRender.Call(r.ctx, ev, 0, uintptr(len(r.vals)*8), uintptr(unsafe.Pointer(&r.vals[0])), uintptr(unsafe.Pointer(&used)), uintptr(unsafe.Pointer(&count)))
		if ok != 0 {
			break
		}
		if e != windows.ERROR_INSUFFICIENT_BUFFER || used > 1<<20 {
			return evItem{}, false
		}
		r.vals = make([]uint64, used/8+1)
	}
	// EVT_VARIANT: 8 bytes de valor, Count (uint32) y Type (uint32).
	v := func(i int) (val uint64, typ uint32) {
		if i >= int(count) {
			return 0, 0
		}
		return r.vals[2*i], uint32(r.vals[2*i+1] >> 32)
	}
	str := func(i int) string {
		p, typ := v(i)
		if typ != 1 || p == 0 { // EvtVarTypeString
			return ""
		}
		// Los textos quedan dentro del mismo buffer, después del arreglo de EVT_VARIANT.
		base := uint64(uintptr(unsafe.Pointer(&r.vals[0])))
		if p < base || p >= base+uint64(used) {
			return ""
		}
		return windows.UTF16PtrToString((*uint16)(unsafe.Add(unsafe.Pointer(&r.vals[0]), p-base)))
	}
	provider := str(sysProvider)
	id, _ := v(sysEventID)
	level, _ := v(sysLevel)
	ft, _ := v(sysTime)
	rec, _ := v(sysRecordID)
	pid, _ := v(sysPID)
	it := evItem{channel: str(sysChannel), rec: rec}
	it.line = core.LogLine{
		TS:     int64(ft-116444736000000000) / 10000, // FILETIME (100 ns desde 1601) → ms desde 1970
		Host:   host,
		Source: "eventlog",
		Unit:   provider,
		Level:  eventLevel(uint8(level)),
		Msg:    r.message(provider, ev, uint16(id)),
		Fields: map[string]string{"channel": it.channel, "event_id": strconv.Itoa(int(uint16(id)))},
	}
	if uint32(pid) != 0 {
		it.line.Fields["pid"] = strconv.Itoa(int(uint32(pid)))
	}
	return it, true
}

// eventLevel pasa el nivel del Event Log al de core.LogLine.
func eventLevel(l uint8) string {
	switch l {
	case 1:
		return "crit"
	case 2:
		return "error"
	case 3:
		return "warn"
	case 5:
		return "debug"
	}
	return "info"
}

// message formatea el texto del evento con los recursos del proveedor. Si el proveedor no
// tiene textos en este equipo, queda un texto genérico con el id.
func (r *eventRenderer) message(provider string, ev uintptr, id uint16) string {
	pub, ok := r.pubs[provider]
	if !ok {
		if len(r.pubs) >= 128 { // no crecer sin límite: se vuelve a abrir lo que haga falta
			for _, h := range r.pubs {
				if h != 0 {
					procEvtClose.Call(h)
				}
			}
			clear(r.pubs)
		}
		p, _ := windows.UTF16PtrFromString(provider)
		pub, _, _ = procEvtOpenPublisherMetadat.Call(0, uintptr(unsafe.Pointer(p)), 0, 0, 0)
		r.pubs[provider] = pub
	}
	fallback := fmt.Sprintf("Evento %d de %s (sin texto en este equipo)", id, provider)
	if pub == 0 {
		return fallback
	}
	for {
		var used uint32
		ok, _, e := procEvtFormatMessage.Call(pub, ev, 0, 0, 0, 1, uintptr(len(r.msg)), uintptr(unsafe.Pointer(&r.msg[0])), uintptr(unsafe.Pointer(&used))) // EvtFormatMessageEvent
		if ok == 0 && e == windows.ERROR_INSUFFICIENT_BUFFER && used < 1<<20 {
			r.msg = make([]uint16, used)
			continue
		}
		// 15029 (ERROR_EVT_UNRESOLVED_VALUE_INSERT) igual deja el texto, con algún %1 sin llenar.
		if ok == 0 && e != windows.Errno(15029) || used == 0 {
			return fallback
		}
		return cleanMessage(windows.UTF16ToString(r.msg[:used]))
	}
}

// cleanMessage saca los \r y los espacios de los costados y corta los mensajes largos.
func cleanMessage(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if len(s) > maxMsgBytes {
		s = strings.ToValidUTF8(s[:maxMsgBytes], "") + "…"
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return s
}
