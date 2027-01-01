package hosts

// Firmware de las placas: se sube desde la UI, con `pio run -t ota` o lo arma el server
// (builder.go), y queda en <DataDir>/firmware/<placa>/<id>.bin. El id son los primeros 8 bytes
// del SHA-256 del .elf, que el compilador deja adentro del .bin y la placa también sabe leer del
// que está corriendo.

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	maxFirmware  = 8 << 20
	keepFirmware = 5 // por placa, además de la instalada
	libraryMark  = "sentinel-esp/"
)

// Firmware es una versión guardada de una placa.
type Firmware struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Source  string `json:"source"` // upload | build
	Size    int64  `json:"size"`
	MD5     string `json:"-"`
	Created int64  `json:"created"`
}

// chips son los chip_id del encabezado de una imagen del ESP-IDF.
var chips = map[int]string{0: "esp32", 2: "esp32-s2", 5: "esp32-c3", 9: "esp32-s3", 12: "esp32-c2", 13: "esp32-c6", 16: "esp32-h2", 18: "esp32-p4"}

func chipName(id int) string {
	if n := chips[id]; n != "" {
		return n
	}
	return fmt.Sprintf("esp (chip %d)", id)
}

// parseFirmware lee el id y el chip de un firmware.bin y comprueba que esté entero y que traiga
// la librería: sin ella la placa se quedaría sin actualizaciones por WiFi.
func parseFirmware(b []byte) (id string, chip int, err error) {
	const header, desc = 24, 32 // encabezado de la imagen; el esp_app_desc_t va después del primer segmento
	if len(b) < desc+256 || b[0] != 0xE9 || binary.LittleEndian.Uint32(b[desc:]) != 0xABCD5432 {
		return "", 0, errors.New("no es un firmware.bin de ESP32 (el de .pio/build/<env>/firmware.bin)")
	}
	if b[header-1] == 1 {
		body, sum := b[:len(b)-sha256.Size], b[len(b)-sha256.Size:]
		if got := sha256.Sum256(body); !bytes.Equal(got[:], sum) {
			return "", 0, errors.New("el firmware llegó incompleto o dañado")
		}
	}
	if !bytes.Contains(b, []byte(libraryMark)) {
		return "", 0, errors.New("este firmware no incluye sentinel-esp: la placa se quedaría sin actualizaciones por WiFi")
	}
	elf := b[desc+144 : desc+144+8]
	if bytes.Equal(elf, make([]byte, 8)) {
		return "", 0, errors.New("el firmware no trae el hash del .elf: no se lo podría reconocer")
	}
	return hex.EncodeToString(elf), int(binary.LittleEndian.Uint16(b[12:])), nil
}

func (m *Module) firmwarePath(host, id string) string {
	return filepath.Join(m.env.DataDir, "firmware", host, id+".bin")
}

// addFirmware valida y guarda un firmware para la placa host.
func (m *Module) addFirmware(host, version, source string, b []byte) (Firmware, error) {
	id, chip, err := parseFirmware(b)
	if err != nil {
		return Firmware{}, errUpdate{400, err.Error()}
	}
	m.mu.Lock()
	isDevice, h := m.kinds[host] == kindDevice, m.hosts[host]
	var arch string
	var appMax uint64
	if h != nil {
		arch = h.Arch
		if h.Device != nil {
			appMax = h.Device.AppMax
		}
	}
	m.mu.Unlock()
	switch {
	case !isDevice:
		return Firmware{}, errUpdate{404, "no existe esa placa"}
	case arch != "" && arch != chipName(chip):
		return Firmware{}, errUpdate{400, fmt.Sprintf("el firmware es para %s y la placa es %s", chipName(chip), arch)}
	case appMax > 0 && uint64(len(b)) > appMax:
		return Firmware{}, errUpdate{400, fmt.Sprintf("no entra: ocupa %d KB y la placa tiene lugar para %d KB", len(b)/1024, appMax/1024)}
	}
	if version = truncate(version, 80); version == "" {
		version = id[:8]
	}
	sum := md5.Sum(b)
	fw := Firmware{ID: id, Version: version, Source: source, Size: int64(len(b)), MD5: hex.EncodeToString(sum[:]), Created: m.now().Unix()}
	path := m.firmwarePath(host, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Firmware{}, err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return Firmware{}, err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return Firmware{}, err
	}
	if _, err := m.env.DB.Exec(`INSERT OR REPLACE INTO hosts_firmware(host, id, version, source, size, md5, created) VALUES(?,?,?,?,?,?,?)`,
		host, fw.ID, fw.Version, fw.Source, fw.Size, fw.MD5, fw.Created); err != nil {
		return Firmware{}, err
	}
	m.env.Log.Log("info", "hosts", "firmware guardado", "id", host, "firmware", fw.ID, "version", fw.Version, "source", source)
	m.pruneFirmware(host)
	return fw, nil
}

func (m *Module) firmwares(host string) ([]Firmware, error) {
	rows, err := m.env.DB.Query(`SELECT id, version, source, size, md5, created FROM hosts_firmware WHERE host=? ORDER BY created DESC, id`, host)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Firmware{}
	for rows.Next() {
		var f Firmware
		if err := rows.Scan(&f.ID, &f.Version, &f.Source, &f.Size, &f.MD5, &f.Created); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (m *Module) firmware(host, id string) (f Firmware, ok bool) {
	err := m.env.DB.QueryRow(`SELECT id, version, source, size, md5, created FROM hosts_firmware WHERE host=? AND id=?`, host, id).
		Scan(&f.ID, &f.Version, &f.Source, &f.Size, &f.MD5, &f.Created)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		m.env.Log.Log("warn", "hosts", "no se pudo leer el firmware", "id", host, "err", err)
	}
	return f, err == nil
}

// pruneFirmware deja los últimos keepFirmware; el que corre y el que se está instalando no se tocan.
func (m *Module) pruneFirmware(host string) {
	list, err := m.firmwares(host)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	m.mu.Lock()
	if h := m.hosts[host]; h != nil && h.Device != nil {
		keep[h.Device.Firmware] = true
	}
	if u := m.updates[host]; u != nil && u.State == updUpdating {
		keep[u.Firmware] = true
	}
	m.mu.Unlock()
	n := 0
	for _, f := range list {
		if keep[f.ID] {
			continue
		}
		if n++; n > keepFirmware {
			m.env.DB.Exec(`DELETE FROM hosts_firmware WHERE host=? AND id=?`, host, f.ID)
			os.Remove(m.firmwarePath(host, f.ID))
		}
	}
}

// installFirmware pide que la placa instale un firmware guardado.
func (m *Module) installFirmware(host, id string) (Summary, error) {
	fw, ok := m.firmware(host, id)
	if !ok {
		return Summary{}, errUpdate{404, "no existe ese firmware"}
	}
	now := m.now()
	m.mu.Lock()
	h := m.hosts[host]
	var err error
	switch {
	case h == nil || h.Device == nil || !m.summaryLocked(h, now).Online:
		err = errUpdate{409, "la placa está offline: instalalo cuando vuelva"}
	case h.Device.Firmware == id:
		err = errUpdate{409, "la placa ya está corriendo ese firmware"}
	}
	if err != nil {
		m.mu.Unlock()
		return Summary{}, err
	}
	u := AgentUpdate{Version: fw.Version, Firmware: id, State: updUpdating, Requested: now.Unix()}
	m.updates[host] = &u
	s := m.summaryLocked(h, now)
	ch := updChange{host, m.nameLocked(host), u}
	from := h.Version
	m.installs[host] = &Install{State: updUpdating, Firmware: id, Version: fw.Version, Started: now.Unix(), Log: []InstallLine{}}
	m.mu.Unlock()
	m.announce(ch, from)
	m.installStep(host, id, func(_ *Install, say func(level, msg string)) {
		say("info", fmt.Sprintf("pedido: instalar %s (%d KB)", fw.Version, fw.Size/1024))
		say("info", fmt.Sprintf("ahora corre %s: se espera su próximo envío", from))
	})
	m.env.Bus.Publish(TopicLive(host), s)
	return s, nil
}

// ---------- rutas (UI y `pio run -t ota`) ----------

var fwIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (m *Module) firmwareRoutes(mux *http.ServeMux) {
	// Instalar un programa en una placa no puede dispararse desde otra página abierta en el
	// navegador: se rechazan los pedidos de otro origen.
	guard := http.NewCrossOriginProtection()
	handle := func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error) {
		mux.Handle(pattern, guard.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			err := fn(w, r)
			var eu errUpdate
			switch {
			case errors.As(err, &eu):
				writeErr(w, eu.code, eu.msg)
			case err != nil:
				writeErr(w, http.StatusInternalServerError, err.Error())
			}
		})))
	}
	handle("GET /api/hosts/{id}/firmware", func(w http.ResponseWriter, r *http.Request) error {
		host := r.PathValue("id")
		list, err := m.firmwares(host)
		if err != nil {
			return err
		}
		repo, err := m.repo(host)
		if err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": list, "repo": repo, "build": m.buildOf(host), "install": m.installOf(host)})
		return nil
	})
	handle("POST /api/hosts/{id}/firmware", func(w http.ResponseWriter, r *http.Request) error {
		// El plazo para leer el cuerpo: un .bin por una conexión lenta.
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Minute))
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFirmware))
		if err != nil {
			return errUpdate{400, "no se pudo leer el firmware (como mucho 8 MB)"}
		}
		host := r.PathValue("id")
		fw, err := m.addFirmware(host, r.Header.Get("X-Firmware-Version"), "upload", b)
		if err != nil {
			return err
		}
		if r.URL.Query().Get("install") == "1" {
			if _, err := m.installFirmware(host, fw.ID); err != nil {
				return err
			}
		}
		writeJSON(w, http.StatusCreated, fw)
		return nil
	})
	handle("POST /api/hosts/{id}/firmware/{fw}/install", func(w http.ResponseWriter, r *http.Request) error {
		s, err := m.installFirmware(r.PathValue("id"), r.PathValue("fw"))
		if err == nil {
			writeJSON(w, http.StatusAccepted, s)
		}
		return err
	})
	m.buildRoutes(handle)
}

// serveFirmware manda el .bin a la placa: solo el que tiene pedido instalar.
func (m *Module) serveFirmware(w http.ResponseWriter, r *http.Request) {
	host, ok := m.deviceFor(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "token inválido")
		return
	}
	id := r.PathValue("fw")
	m.mu.Lock()
	u := m.updates[host]
	wanted := u != nil && u.State == updUpdating && u.Firmware == id
	m.mu.Unlock()
	if !wanted || !fwIDRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "ese firmware no está pedido")
		return
	}
	b, err := os.ReadFile(m.firmwarePath(host, id))
	if err != nil {
		writeErr(w, http.StatusNotFound, "falta el archivo del firmware")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(len(b)))
	say := func(level, format string, args ...any) {
		m.installStep(host, id, func(in *Install, say func(level, msg string)) {
			in.fetched = true
			say(level, fmt.Sprintf(format, args...))
		})
	}
	say("info", "la placa empezó a bajar el firmware")
	start, step := time.Now(), 1
	for off := 0; off < len(b); {
		n, err := w.Write(b[off:min(off+4<<10, len(b))])
		if err != nil {
			say("error", "se cortó la descarga: %d de %d KB", off/1024, len(b)/1024)
			return
		}
		if off += n; off < len(b) && off*10/len(b) >= step {
			say("info", "bajó %d de %d KB", off/1024, len(b)/1024)
			step = off*10/len(b) + 1
		}
	}
	if http.NewResponseController(w).Flush() != nil {
		return
	}
	say("info", "descarga completa en %d s: la placa lo verifica y se reinicia", int(time.Since(start).Seconds()+0.5))
}
