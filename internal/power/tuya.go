package power

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Lectura de un enchufe Tuya con medidor por red local (protocolos 3.4 y 3.5), sin pasar por
// la nube. Portado de consumo-pc.

const (
	tuyaNegStart  = 0x03
	tuyaNegResp   = 0x04
	tuyaNegFinish = 0x05
	tuyaQuery     = 0x10
	tuyaUpdateDPS = 0x12

	tuyaTimeout = 2 * time.Second
	tuyaRetry   = 30 * time.Second // espera antes de reintentar si el enchufe no responde

	tuyaScanEvery = 2 * time.Minute // cada cuánto se lo busca en la red si no está en su IP
)

type tuyaPlug struct {
	deviceID string
	localKey string
	ip       string
	v35      bool
	scan     bool // buscarlo en la red si no responde en su IP
	logf     func(msg string, kv ...any)
	onIP     func(ip string) // se encontró en otra IP

	conn    net.Conn
	key     []byte // clave local durante la negociación, después la de sesión
	seq     uint32
	dps     map[string]float64
	retryAt time.Time
	scanAt  time.Time
	lastErr string
}

func newTuyaPlug(deviceID, localKey, ip, version string) *tuyaPlug {
	return &tuyaPlug{deviceID: deviceID, localKey: localKey, ip: ip, v35: version != "3.4",
		logf: func(string, ...any) {}, onIP: func(string) {}}
}

func (p *tuyaPlug) close() {
	if p.conn != nil {
		p.conn.Close()
		p.conn = nil
	}
}

// watts devuelve la potencia que mide el enchufe; ok es false si no se pudo leer.
func (p *tuyaPlug) watts() (w float64, ok bool) {
	err := p.read()
	if err != nil {
		if p.conn != nil {
			p.conn.Close()
			p.conn = nil
		}
		if msg := err.Error(); msg != p.lastErr && msg != "" {
			p.lastErr = msg
			p.logf("el enchufe no responde", "err", err)
		}
		return 0, false
	}
	if p.lastErr != "" {
		p.lastErr = ""
		p.logf("enchufe conectado", "ip", p.ip)
	}
	// cur_power viene en décimas de watt: DP 19 en los enchufes actuales, 5 en los viejos.
	for _, dp := range []string{"19", "5"} {
		if v, found := p.dps[dp]; found {
			return v / 10, true
		}
	}
	return 0, false
}

func (p *tuyaPlug) read() error {
	if p.conn == nil {
		if time.Now().Before(p.retryAt) {
			return errors.New(p.lastErr)
		}
		p.retryAt = time.Now().Add(tuyaRetry)
		if err := p.connect(); err != nil && (!p.scan || !p.discover()) {
			return err
		}
	}
	p.conn.SetDeadline(time.Now().Add(tuyaTimeout))
	// Sin este pedido el enchufe solo informa la potencia cuando cambia bastante.
	if err := p.send(tuyaUpdateDPS, []byte(`{"dpId":[18,19,20]}`)); err != nil {
		return err
	}
	id := p.deviceID
	q := fmt.Sprintf(`{"gwId":"%s","devId":"%s","uid":"%s","t":"%d"}`, id, id, id, time.Now().Unix())
	if err := p.send(tuyaQuery, []byte(q)); err != nil {
		return err
	}
	for {
		cmd, body, err := p.recv()
		if err != nil {
			return err
		}
		p.merge(body)
		if cmd == tuyaQuery {
			return nil
		}
	}
}

// discover busca el enchufe en la red de la IP configurada (/24), por si el router se la cambió.
// La clave local hace de prueba: solo el enchufe correcto completa la negociación.
func (p *tuyaPlug) discover() bool {
	base := net.ParseIP(p.ip).To4()
	if base == nil || time.Now().Before(p.scanAt) {
		return false
	}
	p.scanAt = time.Now().Add(tuyaScanEvery)
	open := make(chan string, 254)
	var wg sync.WaitGroup
	for i := 1; i < 255; i++ {
		ip := net.IPv4(base[0], base[1], base[2], byte(i)).String()
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, "6668"), tuyaTimeout); err == nil {
				c.Close()
				open <- ip
			}
		}()
	}
	wg.Wait()
	close(open)
	old := p.ip
	for ip := range open {
		if p.conn != nil {
			p.conn.Close()
		}
		p.ip = ip
		if p.connect() == nil {
			p.logf("enchufe encontrado en otra IP", "antes", old, "ahora", ip)
			p.onIP(ip)
			return true
		}
	}
	p.ip = old
	return false
}

// connect abre la conexión y negocia la clave de sesión.
func (p *tuyaPlug) connect() error {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(p.ip, "6668"), tuyaTimeout)
	if err != nil {
		return err
	}
	p.conn, p.key, p.seq, p.dps = conn, []byte(p.localKey), 0, map[string]float64{}
	conn.SetDeadline(time.Now().Add(tuyaTimeout))

	local := make([]byte, 16)
	rand.Read(local)
	if err := p.send(tuyaNegStart, local); err != nil {
		return err
	}
	var resp []byte
	for cmd := uint32(0); cmd != tuyaNegResp; {
		if cmd, resp, err = p.recv(); err != nil {
			return fmt.Errorf("negociación (¿local_key o versión incorrecta?): %w", err)
		}
	}
	// La respuesta es el nonce del enchufe seguido del HMAC del nuestro.
	i := bytes.Index(resp, hmacSum(p.key, local))
	if i < 16 {
		return errors.New("negociación: respuesta inválida (¿local_key incorrecta?)")
	}
	remote := resp[i-16 : i]
	if err := p.send(tuyaNegFinish, hmacSum(p.key, remote)); err != nil {
		return err
	}
	x := make([]byte, 16)
	for j := range x {
		x[j] = local[j] ^ remote[j]
	}
	block, _ := aes.NewCipher(p.key)
	session := make([]byte, 16)
	if p.v35 {
		gcm, _ := cipher.NewGCM(block)
		session = gcm.Seal(nil, local[:12], x, nil)[:16]
	} else {
		block.Encrypt(session, x)
	}
	p.key = session
	return nil
}

func hmacSum(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func (p *tuyaPlug) send(cmd uint32, payload []byte) error {
	p.seq++
	block, err := aes.NewCipher(p.key)
	if err != nil {
		return err
	}
	be := binary.BigEndian
	var f []byte
	if p.v35 {
		gcm, _ := cipher.NewGCM(block)
		f = make([]byte, 18, 18+12+len(payload)+20)
		be.PutUint32(f[0:], 0x00006699)
		be.PutUint32(f[6:], p.seq)
		be.PutUint32(f[10:], cmd)
		be.PutUint32(f[14:], uint32(12+len(payload)+16))
		iv := make([]byte, 12)
		rand.Read(iv)
		f = append(f, iv...)
		f = gcm.Seal(f, iv, payload, f[4:18])
		f = be.AppendUint32(f, 0x00009966)
	} else {
		pad := 16 - len(payload)%16
		ct := append(append([]byte{}, payload...), bytes.Repeat([]byte{byte(pad)}, pad)...)
		for i := 0; i < len(ct); i += 16 {
			block.Encrypt(ct[i:], ct[i:])
		}
		f = make([]byte, 16, 16+len(ct)+36)
		be.PutUint32(f[0:], 0x000055aa)
		be.PutUint32(f[4:], p.seq)
		be.PutUint32(f[8:], cmd)
		be.PutUint32(f[12:], uint32(len(ct)+36))
		f = append(f, ct...)
		f = append(f, hmacSum(p.key, f)...)
		f = be.AppendUint32(f, 0x0000aa55)
	}
	_, err = p.conn.Write(f)
	return err
}

// recv lee un mensaje y devuelve su contenido descifrado.
func (p *tuyaPlug) recv() (cmd uint32, body []byte, err error) {
	be := binary.BigEndian
	block, err := aes.NewCipher(p.key)
	if err != nil {
		return 0, nil, err
	}
	hdrLen := 16
	if p.v35 {
		hdrLen = 18
	}
	hdr := make([]byte, hdrLen)
	if _, err = io.ReadFull(p.conn, hdr); err != nil {
		return 0, nil, err
	}
	cmd = be.Uint32(hdr[hdrLen-8:])
	n := int(be.Uint32(hdr[hdrLen-4:]))
	if p.v35 {
		n += 4 // el sufijo no está contado
	}
	if n < 28 || n > 1<<16 {
		return 0, nil, errors.New("mensaje con longitud inválida")
	}
	buf := make([]byte, n)
	if _, err = io.ReadFull(p.conn, buf); err != nil {
		return 0, nil, err
	}
	if p.v35 {
		gcm, _ := cipher.NewGCM(block)
		body, err = gcm.Open(nil, buf[:12], buf[12:n-4], hdr[4:18])
		return cmd, body, err
	}
	ct := buf[:n-36] // sin HMAC ni sufijo
	if len(ct)%16 == 4 {
		ct = ct[4:] // código de retorno
	}
	if len(ct)%16 != 0 {
		return 0, nil, errors.New("mensaje con tamaño inválido")
	}
	for i := 0; i < len(ct); i += 16 {
		block.Decrypt(ct[i:], ct[i:])
	}
	if len(ct) > 0 {
		if pad := int(ct[len(ct)-1]); pad >= 1 && pad <= 16 {
			ct = ct[:len(ct)-pad]
		}
	}
	return cmd, ct, nil
}

// merge guarda los valores numéricos que traiga el mensaje, sea una respuesta o un aviso de cambio.
func (p *tuyaPlug) merge(body []byte) {
	i := bytes.IndexByte(body, '{') // saltea el código de retorno y el encabezado de versión
	if i < 0 {
		return
	}
	var m struct {
		Dps  map[string]any `json:"dps"`
		Data struct {
			Dps map[string]any `json:"dps"`
		} `json:"data"`
	}
	if json.Unmarshal(body[i:], &m) != nil {
		return
	}
	for _, dps := range []map[string]any{m.Dps, m.Data.Dps} {
		for k, v := range dps {
			if f, ok := v.(float64); ok {
				p.dps[k] = f
			}
		}
	}
}
