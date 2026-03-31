// Package proxy implementa o proxy HTTP/HTTPS com interceptação MITM.
package proxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/tokenmon/tokenmon/internal/cert"
	"github.com/tokenmon/tokenmon/internal/intercept"
	"github.com/tokenmon/tokenmon/internal/storage"
)

// TargetHost é o host que interceptamos. Todos os outros são tunelados.
const TargetHost = "api.anthropic.com"

// Proxy é o servidor proxy local do tokenmon.
type Proxy struct {
	ca        *cert.CA
	db        *storage.DB
	sessionID string
	stepCount int
	listener  net.Listener
	Addr      string
}

// New cria e inicia o proxy numa porta aleatória disponível.
func New(ca *cert.CA, db *storage.DB, sessionID string) (*Proxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // porta 0 = SO escolhe
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}

	p := &Proxy{
		ca:        ca,
		db:        db,
		sessionID: sessionID,
		listener:  ln,
		Addr:      ln.Addr().String(),
	}
	return p, nil
}

// Start inicia o loop de accept em background.
func (p *Proxy) Start(ctx context.Context) {
	go func() {
		for {
			conn, err := p.listener.Accept()
			if err != nil {
				select {
				case <-ctx.Done():
					return
				default:
					continue
				}
			}
			go p.handle(conn)
		}
	}()
}

// Stop encerra o listener.
func (p *Proxy) Stop() {
	p.listener.Close()
}

// handle processa uma conexão TCP do cliente.
func (p *Proxy) handle(conn net.Conn) {
	defer conn.Close()

	// Lê o primeiro request (deve ser CONNECT para HTTPS)
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}

	if req.Method == http.MethodConnect {
		p.handleConnect(conn, br, req)
	} else {
		// HTTP puro (raro, mas tratamos)
		p.handlePlainHTTP(conn, req)
	}
}

// handleConnect processa um CONNECT tunnel.
func (p *Proxy) handleConnect(conn net.Conn, br *bufio.Reader, req *http.Request) {
	host := req.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}
	hostname := strings.Split(host, ":")[0]

	// Confirma o tunnel
	conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))

	if hostname == TargetHost {
		// MITM: interceptamos e inspecionamos
		p.mitmConnect(conn, hostname)
	} else {
		// Tunnel transparente: só copiamos bytes
		tunnel(conn, host)
	}
}

// handlePlainHTTP encaminha um request HTTP simples.
func (p *Proxy) handlePlainHTTP(conn net.Conn, req *http.Request) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	resp.Write(conn)
}

// tunnel copia bytes entre cliente e servidor sem inspecionar.
func tunnel(client net.Conn, addr string) {
	server, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return
	}
	defer server.Close()

	done := make(chan struct{}, 2)
	copy := func(dst, src net.Conn) {
		io.Copy(dst, src)
		done <- struct{}{}
	}
	go copy(server, client)
	go copy(client, server)
	<-done
}

// nextStep retorna o próximo número de etapa (thread-safe não é necessário
// pois as goroutines do proxy não são concorrentes para o mesmo sessionID).
func (p *Proxy) nextStep() int {
	p.stepCount++
	return p.stepCount
}

// logStep loga no stdout para feedback imediato ao usuário.
func logStep(cd *intercept.CallData, cost float64, durationMs int) {
	totalTokens := cd.InputTokens + cd.CacheReadInputTokens + cd.CacheCreationInputTokens + cd.OutputTokens
	tools := ""
	if cd.ToolCalls != "" {
		tools = "  [" + cd.ToolCalls + "]"
	}
	log.Printf("[tokenmon] %s | %dtok | $%.5f | %dms%s",
		cd.Model, totalTokens, cost, durationMs, tools)
}
