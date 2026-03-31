// Package cert gera e gerencia o CA local usado para interceptação TLS.
// A chave privada nunca sai da máquina do usuário.
package cert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// CA representa o Certificate Authority local do tokenmon.
type CA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey

	mu    sync.RWMutex
	cache map[string]*tls.Certificate // host → cert gerado
}

// Dir retorna o diretório de dados do tokenmon.
func Dir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".tokenmon")
}

// CACertPath retorna o caminho do certificado público do CA (para o cliente confiar).
func CACertPath() string {
	return filepath.Join(Dir(), "ca-cert.pem")
}

// Load carrega ou gera o CA local.
func Load() (*CA, error) {
	if err := os.MkdirAll(Dir(), 0700); err != nil {
		return nil, fmt.Errorf("criar dir tokenmon: %w", err)
	}

	keyPath := filepath.Join(Dir(), "ca-key.pem")
	certPath := CACertPath()

	// Gera se não existir
	if _, err := os.Stat(keyPath); os.IsNotExist(err) {
		if err := generate(keyPath, certPath); err != nil {
			return nil, fmt.Errorf("gerar CA: %w", err)
		}
	}

	return load(keyPath, certPath)
}

// TLSConfig retorna uma tls.Config que usa este CA para assinar certs de domínios.
// Usado no lado do cliente do proxy (apresentamos certs falsos para o Claude Code).
func (ca *CA) TLSConfig(host string) (*tls.Config, error) {
	cert, err := ca.certFor(host)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates: []tls.Certificate{*cert},
		NextProtos:   []string{"http/1.1"}, // força HTTP/1.1, evita complexidade do h2
	}, nil
}

// certFor retorna (com cache) um certificado TLS para o host dado.
func (ca *CA) certFor(host string) (*tls.Certificate, error) {
	ca.mu.RLock()
	if c, ok := ca.cache[host]; ok {
		ca.mu.RUnlock()
		return c, nil
	}
	ca.mu.RUnlock()

	ca.mu.Lock()
	defer ca.mu.Unlock()

	// Double-check após adquirir write lock
	if c, ok := ca.cache[host]; ok {
		return c, nil
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}

	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		return nil, err
	}

	tlsCert := &tls.Certificate{
		Certificate: [][]byte{certDER},
		PrivateKey:  key,
	}

	ca.cache[host] = tlsCert
	return tlsCert, nil
}

// generate cria um novo CA e salva em disco.
func generate(keyPath, certPath string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}

	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "tokenmon local CA", Organization: []string{"tokenmon"}},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour), // 10 anos
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}

	// Salva chave privada
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := writePEM(keyPath, "EC PRIVATE KEY", keyDER, 0600); err != nil {
		return err
	}

	// Salva certificado público
	return writePEM(certPath, "CERTIFICATE", certDER, 0644)
}

// load lê CA do disco.
func load(keyPath, certPath string) (*CA, error) {
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}

	block, _ := pem.Decode(keyPEM)
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA key: %w", err)
	}

	block, _ = pem.Decode(certPEM)
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CA cert: %w", err)
	}

	return &CA{
		cert:  cert,
		key:   key,
		cache: make(map[string]*tls.Certificate),
	}, nil
}

func writePEM(path, pemType string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer f.Close()
	return pem.Encode(f, &pem.Block{Type: pemType, Bytes: data})
}
