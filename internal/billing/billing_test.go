package billing

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
	_ "modernc.org/sqlite"
)

// Todo lo de acá usa la factura sintética de testdata (números inventados).

func approx(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %v, se esperaba %v", what, got, want)
	}
}

// syntheticDoc arma el Doc de la factura sintética, con el gráfico de barras posicionado.
func syntheticDoc(t *testing.T) *Doc {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("testdata", "edenor_sintetica.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// Etiquetas AA/MM en Y=100 y valores arriba, a distintas alturas (como las barras).
	labels := Row{Y: 100, Segs: []Seg{
		{X0: 40, X1: 60, Text: "25/01"}, {X0: 80, X1: 100, Text: "25/02"},
		{X0: 120, X1: 140, Text: "25/03"}, {X0: 160, X1: 180, Text: "25/04"}, {X0: 200, X1: 220, Text: "24/04"},
	}}
	rows := []Row{
		{Y: 180, Segs: []Seg{{X0: 2, X1: 6, Text: "a"}, {X0: 162, X1: 178, Text: "10,00"}}},
		{Y: 170, Segs: []Seg{{X0: 2, X1: 8, Text: "12"}, {X0: 202, X1: 218, Text: "9,00"}}},
		{Y: 140, Segs: []Seg{{X0: 122, X1: 138, Text: "6,30"}}},
		{Y: 130, Segs: []Seg{{X0: 42, X1: 58, Text: "4,10"}, {X0: 82, X1: 98, Text: "5,20"}}},
		labels,
	}
	return &Doc{Text: "\f" + string(text), Pages: [][]Row{rows}}
}

func syntheticBill(t *testing.T) Bill {
	t.Helper()
	res := parseDoc(syntheticDoc(t), "edenor")
	if len(res.Warnings) > 0 {
		t.Fatalf("advertencias en la factura sintética: %q", res.Warnings)
	}
	b := res.Bill
	b.ID = 1
	return b
}

func TestParseSynthetic(t *testing.T) {
	res := parseDoc(syntheticDoc(t), "edenor")
	b := res.Bill
	if len(res.Warnings) > 0 {
		t.Errorf("advertencias: %q", res.Warnings)
	}
	if b.From != "2025-03-10" || b.To != "2025-04-09" || b.Days != 30 || b.KWh != 300 {
		t.Errorf("período/kWh: %s %s %d %v", b.From, b.To, b.Days, b.KWh)
	}
	if b.Category != "T1-R2" || b.Cycle != "mensual" || b.IssueDate != "2025-04-10" {
		t.Errorf("tarifa/emisión: %q %q %q", b.Category, b.Cycle, b.IssueDate)
	}
	approx(t, "cargo fijo", b.Fixed.Amount, 3147.54, 0)
	approx(t, "divisor", b.Fixed.Divisor, 30.5, 0)
	if len(b.Fixed.Tramos) != 2 || b.Fixed.Tramos[1] != (FixedTramo{Days: 20, PriceMonth: 3300}) {
		t.Errorf("tramos fijos: %+v", b.Fixed.Tramos)
	}
	want := []VariableTramo{
		{true, 50, 60, 10}, {true, 0, 66, 20}, {true, 150, 62, 30},
		{false, 80, 150, 30}, {false, 20, 140, 10}, {false, 0, 160, 20},
	}
	if len(b.Variable) != len(want) {
		t.Fatalf("tramos variables: %+v", b.Variable)
	}
	for i, v := range want {
		if b.Variable[i] != v {
			t.Errorf("tramo %d = %+v, se esperaba %+v", i, b.Variable[i], v)
		}
	}
	approx(t, "variable con subsidio", b.VariableSubsidized, 12300, 0)
	approx(t, "variable sin subsidio", b.VariableUnsubsidized, 14800, 0)
	if len(b.Bonuses) != 1 || b.Bonuses[0].Amount != -1000 {
		t.Errorf("bonificaciones: %+v", b.Bonuses)
	}
	approx(t, "conceptos eléctricos", b.Electric, 29247.54, 0)
	if len(b.Taxes) != 4 || b.Taxes[0].Pct != 21 || b.Taxes[1].Pct != 6 || b.Taxes[3].Amount != 2.92 {
		t.Errorf("impuestos: %+v", b.Taxes)
	}
	approx(t, "total impuestos", b.TaxesTotal, 7900.04, 0)
	if len(b.Adjustments) != 2 || b.Adjustments[1].Amount != -250.5 {
		t.Errorf("ajustes: %+v", b.Adjustments)
	}
	approx(t, "subtotal", b.Subtotal, 36397.08, 0)
	approx(t, "alumbrado", b.PublicLighting, 2000, 0)
	approx(t, "subsidio informado", b.SubsidyInformed, 15000, 0)
	approx(t, "total", b.Total, 38397.08, 0)
	if len(b.DueDates) != 2 || b.DueDates[1] != (Due{"2025-04-25", 38600}) {
		t.Errorf("vencimientos: %+v", b.DueDates)
	}
	if b.MeterPrev != 10000 || b.MeterCurr != 10300 {
		t.Errorf("lecturas: %v %v", b.MeterPrev, b.MeterCurr)
	}
	wantH := []DailyUse{{"2025-01", 4.1, false}, {"2025-02", 5.2, false}, {"2025-03", 6.3, false}, {"2025-04", 10, false}, {"2024-04", 9, true}}
	if len(b.History) != len(wantH) {
		t.Fatalf("histórico: %+v", b.History)
	}
	for i, h := range wantH {
		if b.History[i] != h {
			t.Errorf("barra %d = %+v, se esperaba %+v", i, b.History[i], h)
		}
	}
	for k, v := range res.Confidence {
		if v < 0.8 {
			t.Errorf("confianza baja en %s: %v", k, v)
		}
	}
}

// Un tramo roto o un total que no cierra se avisa, no se rechaza.
func TestParseWarnings(t *testing.T) {
	doc := syntheticDoc(t)
	doc.Text = strings.Replace(doc.Text, "(150,00 kWh) x (30 días a", "(150,00 kWh) x (30 días a ", 1)
	doc.Text = strings.ReplaceAll(doc.Text, "38.397,08", "38.999,08")
	res := parseDoc(doc, "edenor")
	if len(res.Warnings) == 0 {
		t.Fatal("se esperaban advertencias por el total que no cierra")
	}
	if res.Confidence["total"] == 1 {
		t.Errorf("la confianza del total debería bajar: %v", res.Confidence["total"])
	}
	// Texto que no es de Edenor: se avisa.
	res = parseDoc(&Doc{Text: "cualquier cosa"}, "edenor")
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "no parece") {
		t.Errorf("advertencias: %q", res.Warnings)
	}
}

func TestParseAR(t *testing.T) {
	for in, want := range map[string]float64{"1.234,56": 1234.56, "-1.000,00": -1000, "12300,00": 12300, "300": 300, "0,0010": 0.001, "$ 2.000,50": 2000.5, "- 250,50": -250.5} {
		if got, ok := parseAR(in); !ok || got != want {
			t.Errorf("parseAR(%q) = %v %v", in, got, ok)
		}
	}
}

func TestTariff(t *testing.T) {
	b := syntheticBill(t)
	p := pricesOf(&b)
	// Último día del período: con subsidio rige el tramo de 30 días (el de 20 días no tuvo
	// kWh); sin subsidio, el de 30 días.
	approx(t, "con subsidio vigente", p.Subsidized.Last, 62, 1e-9)
	approx(t, "con subsidio promedio", p.Subsidized.Avg, 61.5, 1e-9)
	approx(t, "sin subsidio vigente", p.Unsubsidized.Last, 150, 1e-9)
	approx(t, "sin subsidio promedio", p.Unsubsidized.Avg, 148, 1e-9)
	approx(t, "kWh subsidiados", p.SubsidizedKWh, 200, 0)
	approx(t, "kWh subsidiados por día", p.SubsidizedKWhDay, 6.6667, 1e-4)
	if !p.CapReached {
		t.Error("la factura pasó el tope de subsidio")
	}
	approx(t, "cargo fijo mensual", p.FixedMonth, 3300, 0)
	approx(t, "cargo fijo por día", p.FixedDay, 108.1967, 1e-4)
	approx(t, "impuestos %", p.TaxPct, 27.011, 1e-9)
	approx(t, "alumbrado", p.PublicLighting, 2000, 0)

	// Variación contra una factura anterior más barata.
	prev := b
	prev.ID, prev.From, prev.To = 0, "2025-02-08", "2025-03-10"
	prev.Variable = append([]VariableTramo(nil), b.Variable...)
	for i := range prev.Variable {
		prev.Variable[i].PriceKWh *= 0.9
	}
	tr := tariffOf([]Bill{b, prev}, defaultConfig(), nil)
	found := false
	for _, c := range tr.Changes {
		if c.Field == "kwh_unsubsidized" {
			found = true
			approx(t, "aumento sin subsidio %", c.Pct, 11.11, 0.01)
		}
	}
	if !found {
		t.Errorf("no se informó el aumento: %+v", tr.Changes)
	}
	if len(tr.History) != 2 || tr.Cap.Source != "bill" {
		t.Errorf("historia/tope: %d %+v", len(tr.History), tr.Cap)
	}
}

func TestMarginal(t *testing.T) {
	b := syntheticBill(t)
	p := pricesOf(&b)
	c := capOf([]Bill{b}, 0)
	// Tope del período de 30 días: 200 kWh.
	m := marginalOf(p, c, 30, 199)
	if m.Kind != "subsidized" {
		t.Errorf("antes del tope: %+v", m)
	}
	approx(t, "marginal con subsidio", m.Final, 62*1.27011, 1e-4)
	m = marginalOf(p, c, 30, 201)
	if m.Kind != "unsubsidized" || m.CapKWh == nil || *m.CapKWh != 200 {
		t.Errorf("después del tope: %+v", m)
	}
	approx(t, "marginal sin subsidio", m.Final, 150*1.27011, 1e-4)

	// Tope cargado a mano (kWh por mes de 30 días).
	c = capOf([]Bill{b}, 400)
	if c.Source != "setting" || marginalOf(p, c, 30, 300).Kind != "subsidized" {
		t.Errorf("tope a mano: %+v", c)
	}
	// Factura que no pasó el tope: no se sabe el tope y se toma el precio con subsidio.
	under := b
	under.Variable = []VariableTramo{{true, 100, 62, 30}}
	c = capOf([]Bill{under}, 0)
	if c.Known || c.Source != "unknown" || marginalOf(pricesOf(&under), c, 30, 1000).Kind != "subsidized" {
		t.Errorf("tope desconocido: %+v", c)
	}
	// Sin subsidio.
	none := b
	none.Variable = []VariableTramo{{false, 300, 150, 30}}
	c = capOf([]Bill{none}, 0)
	if c.Source != "no_subsidy" || marginalOf(pricesOf(&none), c, 30, 10).Kind != "unsubsidized" {
		t.Errorf("sin subsidio: %+v", c)
	}
}

func TestForecastWithoutEnergy(t *testing.T) {
	b := syntheticBill(t)
	now := time.Date(2025, 4, 20, 12, 0, 0, 0, time.Local)
	fc, err := forecast([]Bill{b}, defaultConfig(), now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if fc.From != "2025-04-10" || fc.To != "2025-05-10" || fc.Days != 30 {
		t.Errorf("período: %s %s %d", fc.From, fc.To, fc.Days)
	}
	approx(t, "días transcurridos", fc.ElapsedDays, 10.5, 0)
	approx(t, "kWh/día", fc.KWhDay.Estimate, 10, 0)
	approx(t, "kWh a la fecha", fc.KWhToDate, 105, 0)
	approx(t, "kWh proyectados", fc.KWhPeriod, 300, 0)
	s := fc.Subsidy
	if s.CapKWh == nil || *s.CapKWh != 200 || s.KWhLeft == nil || *s.KWhLeft != 95 || s.Passed || !s.WillPass || s.CapDate != "2025-04-30" {
		t.Errorf("subsidio: %+v cap=%v left=%v", s, deref(s.CapKWh), deref(s.KWhLeft))
	}
	l := fc.Lines
	approx(t, "cargo fijo", l.Fixed, 3245.90, 0.001)
	approx(t, "variable con subsidio", l.VariableSubsidized.Amount, 12400, 0)
	approx(t, "variable sin subsidio", l.VariableUnsubsidized.Amount, 15000, 0)
	charges := l.Fixed + l.VariableSubsidized.Amount + l.VariableUnsubsidized.Amount
	approx(t, "bonificación proporcional", l.Bonuses, charges*-1000/30247.54, 0.02)
	approx(t, "impuestos", l.TaxesTotal, l.Electric*0.27011, 0.03)
	approx(t, "total", l.Total, l.Electric+l.TaxesTotal+2000, 0.001)
	approx(t, "kWh extra ahora", fc.ExtraKWh.Now, 150*1.27011, 1e-4)
	approx(t, "kWh extra dentro del tope", fc.ExtraKWh.BelowCap, 62*1.27011, 1e-4)

	// Sin alumbrado ni bonificaciones.
	cfg := defaultConfig()
	cfg.Lighting, cfg.BonusMode = false, "none"
	fc2, _ := forecast([]Bill{b}, cfg, now, nil)
	if fc2.Lines.PublicLighting != 0 || fc2.Lines.Bonuses != 0 {
		t.Errorf("settings no aplicados: %+v", fc2.Lines)
	}
	// Si falta cargar una factura, el período se corre al que incluye hoy.
	fc3, _ := forecast([]Bill{b}, defaultConfig(), time.Date(2025, 5, 20, 0, 0, 0, 0, time.Local), nil)
	if fc3.From != "2025-05-11" || len(fc3.Notes) < 2 {
		t.Errorf("período corrido: %s %q", fc3.From, fc3.Notes)
	}
}

func deref(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestForecastWithEnergy(t *testing.T) {
	b := syntheticBill(t)
	now := time.Date(2025, 4, 20, 12, 0, 0, 0, time.Local)
	energy := func(from, to time.Time) map[string]float64 {
		days := to.Sub(from).Hours() / 24
		if from.Before(time.Date(2025, 4, 1, 0, 0, 0, 0, time.Local)) {
			return map[string]float64{"pc": 1.5 * days, "server": 0.5 * days} // período facturado: 2 kWh/día
		}
		return map[string]float64{"pc": 3.5 * days, "server": 0.5 * days} // ahora: 4 kWh/día
	}
	fc, err := forecast([]Bill{b}, defaultConfig(), now, energy)
	if err != nil {
		t.Fatal(err)
	}
	if fc.KWhDay.MeasuredNow == nil || fc.KWhDay.MeasuredPrev == nil {
		t.Fatalf("no usó los enchufes: %+v", fc.KWhDay)
	}
	approx(t, "medido ahora", *fc.KWhDay.MeasuredNow, 4, 1e-6)
	approx(t, "medido antes", *fc.KWhDay.MeasuredPrev, 2, 1e-6)
	approx(t, "kWh/día ajustado", fc.KWhDay.Estimate, 12, 1e-6)
	approx(t, "kWh proyectados", fc.KWhPeriod, 360, 0.01)
	approx(t, "variable sin subsidio", fc.Lines.VariableUnsubsidized.KWh, 160, 0.01)

	// Con el ajuste apagado se ignora.
	cfg := defaultConfig()
	cfg.UseMeasured = false
	fc, _ = forecast([]Bill{b}, cfg, now, energy)
	approx(t, "sin ajuste", fc.KWhDay.Estimate, 10, 0)
	// Si los enchufes no midieron nada en el período anterior, no se ajusta.
	fc, _ = forecast([]Bill{b}, defaultConfig(), now, func(from, to time.Time) map[string]float64 { return nil })
	approx(t, "sin datos previos", fc.KWhDay.Estimate, 10, 0)

	// Base promedio de dos facturas.
	prev := b
	prev.ID, prev.From, prev.To, prev.KWh = 0, "2025-02-08", "2025-03-10", 150
	cfg = defaultConfig()
	cfg.BaseMode, cfg.UseMeasured = "avg", false
	fc, _ = forecast([]Bill{b, prev}, cfg, now, nil)
	approx(t, "base promedio", fc.KWhDay.Base, 7.5, 1e-9)
	if fc.KWhDay.BaseSource != "avg:2" {
		t.Errorf("fuente de la base: %q", fc.KWhDay.BaseSource)
	}
}

// ---------- módulo: base, HTTP y hook ----------

func testModule(t *testing.T) *Module {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	vals := map[string][]byte{}
	env := core.Env{
		DB:    db,
		Bus:   core.NewBus(),
		Prune: core.NewBudget(),
		Settings: &core.Store{
			Get: func(k string) ([]byte, bool) { v, ok := vals[k]; return v, ok },
			Set: func(k string, v []byte) error { vals[k] = v; return nil },
		},
	}
	m := New(env).(*Module)
	m.now = func() time.Time { return time.Date(2025, 4, 20, 12, 0, 0, 0, time.Local) }
	m.energy = func() EnergyFunc { return nil }
	return m
}

func do(t *testing.T, h http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rd = bytes.NewReader(data)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHTTP(t *testing.T) {
	m := testModule(t)
	mux := http.NewServeMux()
	m.Routes(mux)
	if _, ok := core.Hooks.PriceKWh(time.Now()); ok {
		t.Error("PriceKWh sin facturas tendría que dar ok=false")
	}
	if rec := do(t, mux, "GET", "/api/billing/tariff", nil); rec.Code != http.StatusNotFound {
		t.Errorf("tariff sin facturas: %d", rec.Code)
	}

	b := syntheticBill(t)
	b.ID = 0
	rec := do(t, mux, "POST", "/api/billing/bills", b)
	if rec.Code != http.StatusCreated {
		t.Fatalf("alta: %d %s", rec.Code, rec.Body)
	}
	var created billResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Bill.ID == 0 || len(created.Warnings) != 0 {
		t.Errorf("alta: %+v", created)
	}
	if rec := do(t, mux, "POST", "/api/billing/bills", b); rec.Code != http.StatusConflict {
		t.Errorf("período repetido: %d", rec.Code)
	}
	if rec := do(t, mux, "POST", "/api/billing/bills", Bill{From: "2025-01-01"}); rec.Code != http.StatusBadRequest {
		t.Errorf("factura sin hasta: %d", rec.Code)
	}

	var list []Bill
	_ = json.Unmarshal(do(t, mux, "GET", "/api/billing/bills", nil).Body.Bytes(), &list)
	if len(list) != 1 || list[0].Total != b.Total {
		t.Errorf("listado: %+v", list)
	}

	var tr Tariff
	rec = do(t, mux, "GET", "/api/billing/tariff", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &tr)
	if rec.Code != 200 || tr.Subsidized.Last != 62 || tr.Marginal.Kind != "unsubsidized" || tr.Currency != "ARS" {
		t.Errorf("tariff: %d %s", rec.Code, rec.Body)
	}
	var fc Forecast
	rec = do(t, mux, "GET", "/api/billing/forecast", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &fc)
	if rec.Code != 200 || fc.KWhPeriod != 300 || fc.Lines.Total <= 0 {
		t.Errorf("forecast: %d %s", rec.Code, rec.Body)
	}

	// Hook: dentro del período facturado (día 3: rigen los tramos de 30 y de 10 días sin
	// subsidio, ponderados por kWh) y después de la última factura (marginal).
	p, ok := core.Hooks.PriceKWh(time.Date(2025, 3, 12, 15, 0, 0, 0, time.Local))
	if !ok {
		t.Fatal("PriceKWh con factura: ok=false")
	}
	approx(t, "precio histórico", p, 148*1.27011, 1e-4)
	p, _ = core.Hooks.PriceKWh(time.Date(2025, 4, 20, 0, 0, 0, 0, time.Local))
	approx(t, "precio actual", p, 150*1.27011, 1e-4)

	// Setting: con un tope alto el kWh que se suma hoy vuelve a ser con subsidio.
	_ = m.env.Settings.Set("billing.subsidy_cap_kwh_month", []byte("500"))
	m.refreshMarginal()
	p, _ = core.Hooks.PriceKWh(time.Date(2025, 4, 20, 0, 0, 0, 0, time.Local))
	approx(t, "precio actual con tope a mano", p, 62*1.27011, 1e-4)

	// Edición y baja.
	upd := created.Bill
	upd.PublicLighting = 2100
	rec = do(t, mux, "PUT", "/api/billing/bills/"+itoa(upd.ID), upd)
	var updated billResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if rec.Code != 200 || len(updated.Warnings) == 0 {
		t.Errorf("edición (el total ya no cierra y tiene que avisar): %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, mux, "PUT", "/api/billing/bills/999", upd); rec.Code != http.StatusNotFound {
		t.Errorf("edición de una que no existe: %d", rec.Code)
	}
	if rec := do(t, mux, "DELETE", "/api/billing/bills/"+itoa(upd.ID), nil); rec.Code != http.StatusNoContent {
		t.Errorf("baja: %d", rec.Code)
	}
	if len(m.snapshot()) != 0 {
		t.Error("la factura sigue en memoria")
	}
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

func TestParseEndpoint(t *testing.T) {
	m := testModule(t)
	mux := http.NewServeMux()
	m.Routes(mux)
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, _ := w.CreateFormFile("file", "factura.pdf")
	fw.Write([]byte("esto no es un PDF"))
	w.Close()
	req := httptest.NewRequest("POST", "/api/billing/parse", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("archivo que no es PDF: %d %s", rec.Code, rec.Body)
	}
}

func TestPrune(t *testing.T) {
	m := testModule(t)
	for i, from := range []string{"2025-01-01", "2025-02-01", "2025-03-01", "2025-04-01"} {
		b := Bill{Provider: "edenor", From: from, To: from[:8] + "28", KWh: float64(i)}
		if err := b.Check(); err != nil {
			t.Fatal(err)
		}
		if err := m.store.insert(&b); err != nil {
			t.Fatal(err)
		}
	}
	if m.store.size() <= 0 {
		t.Error("size = 0")
	}
	if err := m.store.prune(context.Background(), 1<<30); err != nil {
		t.Fatal(err)
	}
	bills, _ := m.store.list()
	if len(bills) != 2 || bills[1].From != "2025-03-01" {
		t.Errorf("después de podar quedan las dos más nuevas: %+v", bills)
	}
}

func TestLayoutColumns(t *testing.T) {
	g := func(x, y float64, s string) []glyph {
		var out []glyph
		for i, r := range s {
			out = append(out, glyph{x: x + float64(i)*4, y: y, w: 4, size: 8, s: string(r)})
		}
		return out
	}
	var gs []glyph
	gs = append(gs, g(20, 700, "Izq uno")...)
	gs = append(gs, g(120, 700, "1,00")...)
	gs = append(gs, g(330, 700, "Der uno")...)
	gs = append(gs, g(20, 690, "Izq dos")...)
	gs = append(gs, g(330, 690, "Der dos")...)
	gs = append(gs, g(20, 680, "Izq tres")...)
	gs = append(gs, g(330, 680, "Der tres")...)
	// "Izq uno": los glifos van pegados (sin espacio): el espacio sale del propio texto.
	got := layout(groupRows(gs), 600)
	want := "Izq uno   1,00\nIzq dos\nIzq tres\n\nDer uno\nDer dos\nDer tres\n"
	if got != want {
		t.Errorf("layout:\n%q\nse esperaba\n%q", got, want)
	}
}
