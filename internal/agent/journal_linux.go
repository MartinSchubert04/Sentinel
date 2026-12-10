package agent

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// logTail sigue journald con `journalctl -f -o json` solo mientras el server pide logs.
//
// No se pierde ni se acumula: el proceso lector se bloquea cuando el canal está lleno
// (journalctl queda esperando en el pipe), y el agente recuerda el cursor de la última línea
// que el server aceptó. Al volver a arrancar (el server vuelve a pedir logs, el agente se
// reinicia) sigue desde ese cursor con --after-cursor. El cursor se guarda en disco como
// mucho cada 5 minutos, para no escribir la SD del hub en cada push: si el agente se corta
// de golpe, puede repetir hasta 5 minutos de líneas.
type logTail struct {
	host      string
	stateFile string

	cursor  string // última línea aceptada por el server
	saved   string // la que está en disco
	savedAt time.Time
	pending string // cursor de la última línea entregada al loop (sin confirmar)

	cmd    *exec.Cmd
	ch     chan logItem
	notify chan struct{}
	done   chan struct{} // lo cierra stop
	exited chan struct{} // lo cierra el lector cuando journalctl termina
}

func newLogTail(host string) *logTail {
	t := &logTail{host: host, notify: make(chan struct{}, 1)}
	dir := os.Getenv("STATE_DIRECTORY") // systemd StateDirectory=
	if dir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(h, ".local", "state", "sentinel-agent")
		}
	}
	if dir != "" {
		t.stateFile = filepath.Join(strings.Split(dir, ":")[0], "journal.cursor")
		if st, err := os.Stat(t.stateFile); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
			b, _ := os.ReadFile(t.stateFile)
			t.cursor = strings.TrimSpace(string(b))
			t.saved, t.savedAt = t.cursor, time.Now()
		}
	}
	return t
}

// running dice si journalctl sigue vivo (si se murió solo, el loop lo vuelve a arrancar).
func (t *logTail) running() bool {
	if t.cmd == nil {
		return false
	}
	select {
	case <-t.exited:
		return false
	default:
		return true
	}
}

// full avisa cuando hay suficientes líneas esperando como para adelantar el push.
func (t *logTail) full() <-chan struct{} { return t.notify }

func (t *logTail) start() error {
	if t.cmd != nil {
		return nil
	}
	args := []string{"-f", "-o", "json", "--no-pager", "--output-fields=" + journalFields}
	if t.cursor != "" {
		args = append(args, "--after-cursor="+t.cursor)
	} else {
		args = append(args, "-n", "50")
	}
	cmd := exec.Command("journalctl", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // que no quede huérfano
	cmd.Stderr = nil
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	t.cmd = cmd
	t.ch = make(chan logItem, maxLogsPerPush)
	t.done = make(chan struct{})
	t.exited = make(chan struct{})
	go t.read(out, t.ch, t.done, t.exited)
	return nil
}

func (t *logTail) read(out io.Reader, ch chan<- logItem, done <-chan struct{}, exited chan<- struct{}) {
	defer close(exited)
	br := bufio.NewReaderSize(out, maxLineBytes)
	for {
		line, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			for err == bufio.ErrBufferFull { // línea gigante: se descarta entera
				_, err = br.ReadSlice('\n')
			}
			continue
		}
		if err != nil {
			return
		}
		it, ok := parseJournalLine(line, t.host)
		if !ok {
			continue
		}
		select {
		case ch <- it:
		case <-done:
			return
		}
		if len(ch) >= cap(ch)*3/4 {
			select {
			case t.notify <- struct{}{}:
			default:
			}
		}
	}
}

// stop corta journalctl. Lo leído y no confirmado se descarta: se vuelve a leer desde el
// cursor la próxima vez.
func (t *logTail) stop() {
	if t.cmd == nil {
		return
	}
	close(t.done)
	t.cmd.Process.Kill()
	t.cmd.Wait()
	t.cmd, t.ch, t.pending = nil, nil, ""
	t.save(true)
}

// drain agrega a dst hasta max líneas de las que esperan, sin bloquear.
func (t *logTail) drain(dst []core.LogLine, max int) []core.LogLine {
	for len(dst) < max {
		select {
		case it := <-t.ch:
			dst = append(dst, it.line)
			t.pending = it.cursor
		default:
			return dst
		}
	}
	return dst
}

// commit confirma que el server aceptó lo drenado.
func (t *logTail) commit() {
	if t.pending != "" {
		t.cursor, t.pending = t.pending, ""
		t.save(false)
	}
}

func (t *logTail) save(force bool) {
	if t.stateFile == "" || t.cursor == t.saved || (!force && time.Since(t.savedAt) < 5*time.Minute) {
		return
	}
	os.MkdirAll(filepath.Dir(t.stateFile), 0o700)
	tmp := t.stateFile + ".tmp"
	if os.WriteFile(tmp, []byte(t.cursor), 0o600) == nil && os.Rename(tmp, t.stateFile) == nil {
		t.saved, t.savedAt = t.cursor, time.Now()
	}
}
