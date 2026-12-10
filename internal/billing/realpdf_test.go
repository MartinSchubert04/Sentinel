package billing

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestRealBill lee una factura real si SENTINEL_TEST_BILL apunta al PDF. El PDF nunca va al
// repo y el test no tiene ningún valor de la factura: verifica que todo lo leído cierre
// (tramos contra subtotales, conceptos contra el total) y que cada campo esté verificado.
// Con SENTINEL_TEST_BILL_OUT escribe el JSON leído en ese archivo, para revisarlo a mano.
func TestRealBill(t *testing.T) {
	path := os.Getenv("SENTINEL_TEST_BILL")
	if path == "" {
		t.Skip("SENTINEL_TEST_BILL no está: se saltea el test con la factura real")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := PDFText(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	res := parseDoc(doc, "edenor")
	if out := os.Getenv("SENTINEL_TEST_BILL_OUT"); out != "" {
		data, _ := json.MarshalIndent(res, "", "  ")
		if err := os.WriteFile(out, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if len(res.Warnings) > 0 {
		t.Errorf("advertencias: %q", res.Warnings)
	}
	for _, k := range []string{"period", "kwh", "fixed", "variable", "variable_subsidized", "variable_unsubsidized",
		"electric_total", "taxes", "taxes_total", "adjustments", "subtotal", "public_lighting", "total", "due_dates", "history"} {
		if res.Confidence[k] != 1 {
			t.Errorf("confianza de %s = %v, se esperaba 1", k, res.Confidence[k])
		}
	}
	b := res.Bill
	if len(b.Fixed.Tramos) == 0 || len(b.Variable) == 0 || len(b.Taxes) == 0 || len(b.DueDates) == 0 || b.SubsidyInformed == 0 {
		t.Errorf("faltan datos: %d tramos fijos, %d variables, %d impuestos, %d vencimientos, subsidio %v",
			len(b.Fixed.Tramos), len(b.Variable), len(b.Taxes), len(b.DueDates), b.SubsidyInformed)
	}
	// La factura no tiene que traer nada personal: el JSON no menciona cuenta ni domicilio.
	data, _ := json.Marshal(res)
	for _, bad := range []string{"cuenta", "Cuenta", "domicilio", "Domicilio", "CODIGO", "Medidor"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("el resultado menciona %q", bad)
		}
	}
	// Los precios derivados tienen que salir.
	p := pricesOf(&b)
	if p.Subsidized.Last <= 0 || p.Unsubsidized.Last <= 0 || p.FixedMonth <= 0 || p.TaxPct <= 0 {
		t.Errorf("precios incompletos: %+v", p)
	}
}
