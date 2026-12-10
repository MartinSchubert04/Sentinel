package security

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// tsStatus es la parte de `tailscale status --json` que se usa.
type tsStatus struct {
	BackendState string             `json:"BackendState"`
	Self         *tsPeer            `json:"Self"`
	Peer         map[string]*tsPeer `json:"Peer"`
}

type tsPeer struct {
	HostName   string     `json:"HostName"`
	DNSName    string     `json:"DNSName"`
	OS         string     `json:"OS"`
	KeyExpiry  *time.Time `json:"KeyExpiry"`
	Expired    bool       `json:"Expired"`
	ShareeNode bool       `json:"ShareeNode"`
	Online     bool       `json:"Online"`
	Tags       []string   `json:"Tags"`
}

func (p *tsPeer) name() string {
	if p.HostName != "" {
		return p.HostName
	}
	return strings.SplitN(p.DNSName, ".", 2)[0]
}

// tsServeCfg es `tailscale serve status --json` (ipn.ServeConfig): lo publicado y qué va por
// Funnel.
type tsServeCfg struct {
	TCP map[string]json.RawMessage `json:"TCP"`
	Web map[string]struct {
		Handlers map[string]struct {
			Proxy string `json:"Proxy"`
			Path  string `json:"Path"`
			Text  string `json:"Text"`
		} `json:"Handlers"`
	} `json:"Web"`
	AllowFunnel map[string]bool       `json:"AllowFunnel"`
	Foreground  map[string]tsServeCfg `json:"Foreground"`
}

// tsData son las salidas de la CLI (cualquiera puede faltar).
type tsData struct {
	Installed bool
	Status    []byte
	Serve     []byte
	Err       string
}

// readTailscale corre los dos comandos (solo miran).
func readTailscale(ctx context.Context) tsData {
	bin, err := exec.LookPath("tailscale")
	if err != nil {
		return tsData{}
	}
	runc := func(args ...string) ([]byte, error) {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return exec.CommandContext(c, bin, args...).Output()
	}
	d := tsData{Installed: true}
	if d.Status, err = runc("status", "--json"); err != nil {
		d.Err = "tailscale status: " + err.Error()
	}
	d.Serve, _ = runc("serve", "status", "--json")
	return d
}

// tsRuns analiza Tailscale: llaves por vencer, nodos compartidos y lo que se publica.
func tsRuns(d tsData, now time.Time, keyDays int) []*run {
	host := "tailnet"
	keys, shared, funnel, serve := newRun("ts_keys", catTailscale, host), newRun("ts_shared", catTailscale, host),
		newRun("ts_funnel", catTailscale, host), newRun("ts_serve", catTailscale, host)
	all := []*run{keys, shared, funnel, serve}
	if !d.Installed {
		for _, r := range all {
			r.skip("tailscale no está instalado en el server")
		}
		return all
	}
	var st tsStatus
	if d.Err != "" || json.Unmarshal(d.Status, &st) != nil {
		note := nz(d.Err, "no se entendió tailscale status --json")
		keys.Result, keys.Note = resErr, note
		shared.Result, shared.Note = resErr, note
	} else {
		link := "#/red"
		nodes := []*tsPeer{}
		if st.Self != nil {
			nodes = append(nodes, st.Self)
		}
		ids := make([]string, 0, len(st.Peer))
		for id := range st.Peer {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		nShared, withExpiry := 0, 0
		var sharedNames []string
		for _, id := range ids {
			p := st.Peer[id]
			if p.ShareeNode {
				nShared++
				sharedNames = append(sharedNames, p.name())
				continue
			}
			nodes = append(nodes, p)
		}
		for _, p := range nodes {
			if p.KeyExpiry == nil || p.KeyExpiry.IsZero() {
				continue
			}
			withExpiry++
			left := p.KeyExpiry.Sub(now)
			self := p == st.Self
			who := p.name()
			if self {
				who += " (este server)"
			}
			switch {
			case p.Expired || left <= 0:
				keys.add(sevWarn, p.name(), "Llave de Tailscale vencida: "+p.name(),
					"La llave de "+who+" venció: ese nodo no se conecta al tailnet hasta que alguien vuelva a iniciar sesión.",
					"Entrá en ese host y corré tailscale up, o en la consola desactivá el vencimiento de la llave (Disable key expiry) si es un server.",
					"sudo tailscale up --force-reauth", link)
			case left < time.Duration(keyDays)*24*time.Hour:
				sev := sevWarn
				if left < 3*24*time.Hour && self {
					sev = sevCrit
				}
				keys.add(sev, p.name(), fmt.Sprintf("Llave de Tailscale de %s vence en %s", p.name(), daysText(left)),
					fmt.Sprintf("La llave de %s vence el %s: después de eso no se conecta al tailnet hasta que alguien vuelva a iniciar sesión.", who, p.KeyExpiry.Local().Format("02/01/2006")),
					"Para un server conviene desactivar el vencimiento en la consola de Tailscale (Machines → … → Disable key expiry); si no, renovala con tailscale up.",
					"sudo tailscale up --force-reauth", link)
			}
		}
		keys.Note = fmt.Sprintf("%d nodos, %d con vencimiento de llave", len(nodes), withExpiry)
		shared.Note = plural(nShared, "nodo compartido", "nodos compartidos")
		if len(sharedNames) > 0 {
			// Un solo hallazgo: se revisan todos en el mismo lugar de la consola.
			shared.add(sevInfo, "shared", listTitle(sharedNames, "Nodo compartido: ", "nodos compartidos desde otros tailnets"),
				"Son nodos de otro tailnet compartidos con este: su dueño los administra y pueden llegar a lo que les permitan las ACL. "+listMax(sharedNames, 20)+".",
				"Si ya no los usás, sacá el share en la consola de Tailscale (Machines → Share).", "", link)
		}
	}
	// serve y funnel.
	var sv tsServeCfg
	if len(d.Serve) == 0 || json.Unmarshal(d.Serve, &sv) != nil {
		serve.skip("no se pudo leer tailscale serve status")
		funnel.skip("no se pudo leer tailscale serve status")
		return all
	}
	var pub []string
	funnels := map[string]bool{}
	var walk func(c *tsServeCfg)
	walk = func(c *tsServeCfg) {
		for hp, on := range c.AllowFunnel {
			if on {
				funnels[hp] = true
			}
		}
		for hp, w := range c.Web {
			for path, h := range w.Handlers {
				target := nz(h.Proxy, nz(h.Path, "texto"))
				pub = append(pub, hp+path+" → "+target)
			}
		}
		for _, fg := range c.Foreground {
			walk(&fg)
		}
	}
	walk(&sv)
	sort.Strings(pub)
	hps := make([]string, 0, len(funnels))
	for hp := range funnels {
		hps = append(hps, hp)
	}
	sort.Strings(hps)
	for _, hp := range hps {
		funnel.add(sevCrit, hp, "Funnel prendido: "+hp+" es público",
			"tailscale funnel publica "+hp+" en internet: cualquiera, sin estar en el tailnet, llega a lo que sirve ahí. Si no es a propósito, es lo más urgente de la lista (Sentinel no tiene login).",
			"Apagá el funnel de ese puerto. Si es a propósito, aceptá este hallazgo con el motivo.",
			"sudo tailscale funnel --https="+portOf(hp)+" off", "#/apps")
	}
	if len(hps) == 0 {
		funnel.Note = "funnel apagado"
	}
	if len(pub) == 0 {
		serve.Note = "tailscale serve no publica nada"
	} else {
		serve.Note = "publica al tailnet: " + listMax(pub, 15)
	}
	return all
}

func daysText(d time.Duration) string {
	days := int(d.Hours() / 24)
	if days < 1 {
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return plural(days, "día", "días")
}

// portOf: "equipo.example.ts.net:443" → "443".
func portOf(hp string) string {
	if i := strings.LastIndexByte(hp, ':'); i >= 0 {
		return hp[i+1:]
	}
	return "443"
}
