package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUTF8Check(t *testing.T) {
	var got string
	h := utf8Check(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))
	for _, c := range []struct {
		body, ctype string
		code        int
	}{
		{`{"desc":"Música"}`, "application/json", 200},
		{"{\"desc\":\"M\xfasica\"}", "application/json", 400}, // Latin-1
		{"M\xfasica", "text/plain", 200},                      // no es JSON: no se mira
	} {
		r := httptest.NewRequest("PUT", "/api/apps/x", strings.NewReader(c.body))
		r.Header.Set("Content-Type", c.ctype)
		w := httptest.NewRecorder()
		got = ""
		h.ServeHTTP(w, r)
		if w.Code != c.code {
			t.Errorf("%q: código %d, quería %d", c.body, w.Code, c.code)
		}
		if c.code == 200 && got != c.body {
			t.Errorf("%q: el handler recibió %q", c.body, got)
		}
	}
}
