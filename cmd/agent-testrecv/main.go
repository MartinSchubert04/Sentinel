// agent-testrecv es un receptor de prueba para medir el agente sin el server: acepta
// POST /api/hosts/push, valida el payload contra core.AgentPayload y contesta un
// AgentResponse fijo. Solo para desarrollo (ver docs/agent-performance.md).
//
//	agent-testrecv -listen 127.0.0.1:8799 -token prueba [-detail] [-logs] [-tls ca.pem]
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8799", "dirección donde escuchar")
	token := flag.String("token", "prueba", "token que se espera")
	detail := flag.Bool("detail", false, "pedir el detalle")
	logs := flag.Bool("logs", false, "pedir logs")
	interval := flag.Int("interval", 10, "intervalo a pedir, en segundos")
	tlsCA := flag.String("tls", "", "servir https con un certificado propio y escribir su PEM en este archivo (para --ca-file)")
	dump := flag.Bool("dump", false, "mostrar cada payload")
	every := flag.Duration("report", time.Minute, "cada cuánto mostrar el resumen")
	flag.Parse()

	var mu sync.Mutex
	var n, bytesSum, detailN, detailBytes, logLines int
	first := true
	resp, _ := json.Marshal(core.AgentResponse{Interval: *interval, Detail: *detail, Logs: *logs})

	http.HandleFunc("POST /api/hosts/push", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+*token {
			http.Error(w, `{"error":"token"}`, http.StatusUnauthorized)
			return
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		var p core.AgentPayload
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil {
			log.Printf("payload inválido: %v", err)
			http.Error(w, `{"error":"payload"}`, 400)
			return
		}
		mu.Lock()
		n++
		bytesSum += len(b)
		if p.Detail != nil {
			detailN++
			d, _ := json.Marshal(p.Detail)
			detailBytes += len(d)
		}
		logLines += len(p.Logs)
		show := first || *dump
		first = false
		mu.Unlock()
		if show {
			pretty, _ := json.MarshalIndent(p, "", "  ")
			fmt.Printf("%s\n", pretty)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(resp)
	})

	go func() {
		for range time.Tick(*every) {
			mu.Lock()
			avgD := 0
			if detailN > 0 {
				avgD = detailBytes / detailN
			}
			avg := 0
			if n > 0 {
				avg = bytesSum / n
			}
			log.Printf("pushes=%d bytes_promedio=%d detalles=%d bytes_detalle=%d lineas_log=%d", n, avg, detailN, avgD, logLines)
			mu.Unlock()
		}
	}()

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	if *tlsCA != "" {
		cert, err := selfSigned(*tlsCA)
		if err != nil {
			log.Fatal(err)
		}
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}})
	}
	log.Printf("escuchando en %s (detail=%v logs=%v interval=%d tls=%v)", *listen, *detail, *logs, *interval, *tlsCA != "")
	log.Fatal(http.Serve(ln, nil))
}

// selfSigned crea un certificado para localhost y 127.0.0.1 y escribe su PEM en caPath.
func selfSigned(caPath string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "agent-testrecv"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
