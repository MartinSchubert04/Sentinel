package billing

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

const maxUpload = 20 << 20 // 20 MB: una factura pesa menos de 1 MB

func (m *Module) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/billing/bills", m.listBills)
	mux.HandleFunc("GET /api/billing/bills/{id}", m.getBill)
	mux.HandleFunc("POST /api/billing/bills", m.createBill)
	mux.HandleFunc("PUT /api/billing/bills/{id}", m.updateBill)
	mux.HandleFunc("DELETE /api/billing/bills/{id}", m.deleteBill)
	mux.HandleFunc("POST /api/billing/parse", m.parse)
	mux.HandleFunc("GET /api/billing/tariff", m.getTariff)
	mux.HandleFunc("GET /api/billing/forecast", m.getForecast)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// billResponse: la factura guardada y lo que no cierra de ella.
type billResponse struct {
	Bill     Bill     `json:"bill"`
	Warnings []string `json:"warnings"`
}

func (m *Module) listBills(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, m.snapshot())
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("id inválido")
	}
	return id, nil
}

func (m *Module) getBill(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, b := range m.snapshot() {
		if b.ID == id {
			writeJSON(w, http.StatusOK, billResponse{Bill: b, Warnings: nonNil(b.Validate())})
			return
		}
	}
	writeErr(w, http.StatusNotFound, errNotFound.Error())
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// readBill lee y valida una factura del cuerpo del pedido.
func (m *Module) readBill(w http.ResponseWriter, r *http.Request) (Bill, bool) {
	var b Bill
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(&b); err != nil {
		writeErr(w, http.StatusBadRequest, "factura inválida: "+err.Error())
		return b, false
	}
	if b.Provider == "" {
		b.Provider = m.config().Provider
	}
	if err := b.Check(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return b, false
	}
	return b, true
}

func (m *Module) saved(w http.ResponseWriter, status int, b Bill, action string) {
	if err := m.reload(); err != nil {
		m.log("error", "no se pudieron releer las facturas", "err", err)
	}
	m.refreshMarginal()
	if m.env.Bus != nil {
		m.env.Bus.Publish("billing.changed", map[string]any{"id": b.ID, "action": action})
	}
	writeJSON(w, status, billResponse{Bill: b, Warnings: nonNil(b.Validate())})
}

func (m *Module) createBill(w http.ResponseWriter, r *http.Request) {
	b, ok := m.readBill(w, r)
	if !ok {
		return
	}
	b.ID = 0
	if other, err := m.store.samePeriod(b); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if other != 0 {
		writeErr(w, http.StatusConflict, fmt.Sprintf("ya hay una factura de ese período (id %d): editala en vez de cargarla de nuevo", other))
		return
	}
	if err := m.store.insert(&b); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	m.saved(w, http.StatusCreated, b, "create")
}

func (m *Module) updateBill(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	b, ok := m.readBill(w, r)
	if !ok {
		return
	}
	b.ID = id
	exists := false
	for _, x := range m.snapshot() {
		exists = exists || x.ID == id
	}
	if !exists {
		writeErr(w, http.StatusNotFound, errNotFound.Error())
		return
	}
	if other, err := m.store.samePeriod(b); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if other != 0 {
		writeErr(w, http.StatusConflict, fmt.Sprintf("ya hay otra factura de ese período (id %d)", other))
		return
	}
	if err := m.store.update(&b); errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	m.saved(w, http.StatusOK, b, "update")
}

func (m *Module) deleteBill(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := m.store.delete(id); errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	} else if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = m.reload()
	m.refreshMarginal()
	if m.env.Bus != nil {
		m.env.Bus.Publish("billing.changed", map[string]any{"id": id, "action": "delete"})
	}
	w.WriteHeader(http.StatusNoContent)
}

// parse recibe el PDF (multipart, campo "file") y devuelve la factura leída sin guardarla.
// El PDF y su texto no se guardan ni se loguean.
func (m *Module) parse(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "falta el archivo (campo file) o pesa más de 20 MB")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "no se pudo leer el archivo")
		return
	}
	if !bytes.HasPrefix(bytes.TrimLeft(data, "\x00\t\r\n "), []byte("%PDF")) {
		writeErr(w, http.StatusBadRequest, "el archivo no es un PDF")
		return
	}
	doc, err := PDFText(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, parseDoc(doc, m.config().Provider))
}

// parseDoc elige el parser: el de la distribuidora configurada si reconoce el texto, si no
// cualquiera que lo reconozca; si ninguno, el configurado con una advertencia.
func parseDoc(doc *Doc, provider string) ParseResult {
	p := parserByID(provider)
	if p == nil || !p.Detect(doc) {
		var found Parser
		for _, x := range parsers {
			if x.Detect(doc) {
				found = x
				break
			}
		}
		if found != nil {
			p = found
		}
	}
	if p == nil {
		p = parsers[0]
	}
	res := p.Parse(doc)
	if !p.Detect(doc) {
		res.Warnings = append([]string{"el PDF no parece una factura de " + p.Name() + ": revisá todos los campos"}, res.Warnings...)
	}
	res.Warnings = nonNil(res.Warnings)
	return res
}

func (m *Module) getTariff(w http.ResponseWriter, r *http.Request) {
	bills := m.snapshot()
	if len(bills) == 0 {
		writeErr(w, http.StatusNotFound, "todavía no hay facturas cargadas")
		return
	}
	cfg := m.config()
	var fcp *Forecast
	if fc, err := forecast(bills, cfg, m.now(), m.energy()); err == nil {
		fcp = &fc
	}
	writeJSON(w, http.StatusOK, tariffOf(bills, cfg, fcp))
}

func (m *Module) getForecast(w http.ResponseWriter, r *http.Request) {
	bills := m.snapshot()
	if len(bills) == 0 {
		writeErr(w, http.StatusNotFound, "todavía no hay facturas cargadas")
		return
	}
	fc, err := forecast(bills, m.config(), m.now(), m.energy())
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, fc)
}
