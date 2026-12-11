package core

import "testing"

func TestT(t *testing.T) {
	defer SetLang("es")
	err := SetCatalog([]byte(`{
		"Temp alta": "High temp",
		"Host %s offline": "Host %s offline",
		"Disco casi lleno en %s": "Disk almost full on %s",
		"%s encontró %d en %s": "%[3]s: %[1]s found %[2]d",
		"menos de %s %%": "under %s %%",
		"Se resuelve un 10 % debajo del umbral.": "Resolves 10 % below the threshold."
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := T("Temp alta"); got != "Temp alta" {
		t.Errorf("en castellano no traduce: %q", got)
	}
	SetLang("en")
	for in, want := range map[string]string{
		"Temp alta":                              "High temp",
		"Disco casi lleno en hub":                "Disk almost full on hub",
		"trivy encontró 3 en nginx":              "nginx: trivy found 3",
		"menos de 20 %":                          "under 20 %",
		"Se resuelve un 10 % debajo del umbral.": "Resolves 10 % below the threshold.",
		"algo que no está":                       "algo que no está",
		"Disco casi lleno en":                    "Disco casi lleno en",
	} {
		if got := T(in); got != want {
			t.Errorf("T(%q) = %q, quiero %q", in, got, want)
		}
	}
	if got := Tf("Disco casi lleno en %s", "server"); got != "Disk almost full on server" {
		t.Errorf("Tf: %q", got)
	}
	SetLang("fr")
	if Lang() != "es" {
		t.Errorf("un idioma desconocido tiene que quedar en castellano: %q", Lang())
	}
}
