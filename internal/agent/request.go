package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// Pedido de actualización en Linux. El agente corre sin root (DynamicUser), así que no puede
// reemplazar /usr/local/bin/sentinel ni reiniciarse. Cuando el server le pide una versión,
// escribe en su StateDirectory el archivo update-request con esa versión y nada más
// ("1.3.0\n"). sentinel-agent-update.path lo ve y arranca sentinel-agent-update.service, que
// corre como root `sentinel agent update --request <archivo>`: lee el archivo (sin seguir
// links, como mucho 64 bytes), lo borra, acepta solo una versión X.Y.Z y la instala como
// cualquier `agent update` (SHA-256 contra SHA256SUMS de esa release, sin bajar de versión).
// El resultado queda en update-result, en la misma carpeta, para que el agente informe el
// error si lo hubo; si salió bien, el agente vuelve con la versión nueva.

const (
	requestFile = "update-request"
	resultFile  = "update-result"
	maxRequest  = 64
)

// updateResult es lo que deja el updater en update-result.
type updateResult struct {
	Version string `json:"version"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	TS      int64  `json:"ts"`
}

// parseRequest valida el contenido del archivo de pedido: una versión X.Y.Z (con o sin "v")
// y, como mucho, un salto de línea al final. El error nunca repite el contenido.
func parseRequest(b []byte) (string, error) {
	if len(b) > maxRequest {
		return "", errors.New("el pedido es demasiado largo")
	}
	s := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if _, ok := core.ParseSemver(s); !ok {
		return "", errors.New("el pedido no es una versión X.Y.Z")
	}
	return trimV(s), nil
}

// readRequest lee y borra el archivo de pedido. Tiene que ser un archivo común (no un link
// ni otra cosa): la carpeta es del agente y el que lee es root. ok=false si no hay pedido.
func readRequest(path string) (version string, ok bool, err error) {
	st, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", true, err
	}
	defer os.Remove(path) // un pedido se atiende una vez, salga como salga
	if !st.Mode().IsRegular() {
		return "", true, errors.New("el pedido no es un archivo común: se ignora")
	}
	f, err := openNoFollow(path)
	if err != nil {
		return "", true, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxRequest+1))
	if err != nil {
		return "", true, err
	}
	v, err := parseRequest(b)
	return v, true, err
}

// writeResult deja update-result en dir. Se escribe en un temporal nuevo (O_EXCL) y se
// renombra encima: si el agente hubiera puesto un link con ese nombre, se reemplaza el link
// y no se escribe adonde apunta.
func writeResult(dir string, r updateResult) error {
	b, _ := json.Marshal(r)
	f, err := os.CreateTemp(dir, ".update-result-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o644)
	}
	if err == nil {
		err = os.Rename(name, filepath.Join(dir, resultFile))
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// readResult lee update-result de dir: el error del pedido de version hecho desde since, o ""
// si no hay (todavía) un resultado fallido para ese pedido.
func readResult(dir, version string, since time.Time) string {
	f, err := os.Open(filepath.Join(dir, resultFile))
	if err != nil {
		return ""
	}
	defer f.Close()
	var r updateResult
	if json.NewDecoder(io.LimitReader(f, 4096)).Decode(&r) != nil {
		return ""
	}
	if r.OK || r.TS < since.Unix()-1 || r.Version != "" && trimV(r.Version) != trimV(version) {
		return ""
	}
	if r.Error == "" {
		return "el updater falló sin decir por qué"
	}
	return r.Error
}

// runRequest es `agent update --request <archivo>` (sentinel-agent-update.service, root).
func runRequest(path string, o updateOpts) error {
	dir := filepath.Dir(path)
	v, ok, err := readRequest(path)
	if !ok {
		fmt.Fprintln(o.out, "No hay ningún pedido de actualización.")
		return nil
	}
	res := updateResult{Version: v, TS: time.Now().Unix()}
	if err == nil {
		o.version = v
		o.check, o.force, o.downgrade, o.binary = false, false, false, ""
		if _, uerr := ensureUpdateUnits(o.out); uerr != nil {
			fmt.Fprintf(o.out, "No se pudo poner al día el auto-update: %v\n", uerr)
		}
		_, err = doUpdate(o)
	}
	res.OK = err == nil
	if err != nil {
		res.Error = err.Error()
	}
	// Si salió bien, el agente ya se reinició con la versión nueva: el resultado queda solo
	// como registro. Si falló, es lo que el agente le manda al server.
	if werr := writeResult(dir, res); werr != nil {
		fmt.Fprintf(o.out, "No se pudo escribir %s: %v\n", resultFile, werr)
	}
	return err
}
