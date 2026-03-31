package proxy

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/tokenmon/tokenmon/internal/intercept"
)

// mitmConnect faz o handshake TLS com o cliente usando um cert falso,
// conecta ao servidor real com TLS verdadeiro, e intercepta o tráfego.
func (p *Proxy) mitmConnect(clientConn net.Conn, hostname string) {
	// Configura TLS para o lado do cliente (cert gerado pelo nosso CA)
	tlsCfg, err := p.ca.TLSConfig(hostname)
	if err != nil {
		return
	}

	// Faz handshake TLS com o cliente
	clientTLS := tls.Server(clientConn, tlsCfg)
	if err := clientTLS.Handshake(); err != nil {
		return
	}
	defer clientTLS.Close()

	// Conecta ao servidor real com TLS legítimo
	serverConn, err := tls.DialWithDialer(
		&net.Dialer{Timeout: 15 * time.Second},
		"tcp", hostname+":443",
		&tls.Config{ServerName: hostname},
	)
	if err != nil {
		return
	}
	defer serverConn.Close()

	// Processa requests HTTP/1.1 em loop (keep-alive)
	clientBR := bufio.NewReader(clientTLS)
	for {
		req, err := http.ReadRequest(clientBR)
		if err != nil {
			return
		}
		req.RequestURI = ""
		if req.URL.Scheme == "" {
			req.URL.Scheme = "https"
		}
		if req.URL.Host == "" {
			req.URL.Host = hostname
		}

		if isMessagesEndpoint(req) {
			p.interceptRequest(req, clientTLS, serverConn)
		} else {
			forwardRequest(req, clientTLS, serverConn)
		}
	}
}

// isMessagesEndpoint verifica se é o endpoint que queremos interceptar.
func isMessagesEndpoint(req *http.Request) bool {
	return req.Method == http.MethodPost &&
		strings.HasPrefix(req.URL.Path, "/v1/messages")
}

// interceptRequest lê o request completo, encaminha ao servidor,
// e intercepta o response SSE para extrair dados de tokens.
func (p *Proxy) interceptRequest(req *http.Request, client net.Conn, server net.Conn) {
	start := time.Now()

	// Lê e armazena o body do request para extrair model e prompt
	var reqBodyBuf bytes.Buffer
	if req.Body != nil {
		io.TeeReader(req.Body, &reqBodyBuf)
		req.Body = io.NopCloser(io.TeeReader(req.Body, &reqBodyBuf))
	}

	// Lê o body inteiro (necessário para extrair model/prompt)
	reqBody, err := io.ReadAll(req.Body)
	if err != nil {
		forwardRequest(req, client, server)
		return
	}
	req.Body = io.NopCloser(bytes.NewReader(reqBody))
	req.ContentLength = int64(len(reqBody))

	// Extrai model e prompt do request
	model, userPrompt := intercept.ExtractFromRequest(reqBody)

	// Encaminha o request ao servidor real
	if err := req.Write(server); err != nil {
		return
	}

	// Lê o response do servidor
	serverBR := bufio.NewReader(server)
	resp, err := http.ReadResponse(serverBR, req)
	if err != nil {
		return
	}

	// Captura o request-id do response
	requestID := resp.Header.Get("request-id")
	encoding := resp.Header.Get("Content-Encoding")

	// Escreve os headers do response para o cliente
	resp.Write(client)

	// Lê o body e intercepta o SSE
	sseState := &intercept.SSEState{}
	parser := intercept.NewSSEParser(encoding)

	// Lê o body em chunks, parseia SSE e encaminha ao cliente simultaneamente
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			// Encaminha ao cliente
			client.Write(chunk)
			// Parseia o SSE
			events := parser.Feed(chunk)
			for _, ev := range events {
				sseState.ProcessEvent(ev)
			}
		}
		if readErr != nil {
			break
		}
	}

	// Finaliza o parser
	events := parser.Close()
	for _, ev := range events {
		sseState.ProcessEvent(ev)
	}

	// Salva no banco
	cd := sseState.ToCallData(model, userPrompt, requestID)
	if cd != nil {
		durationMs := int(time.Since(start).Milliseconds())
		stepNum := p.nextStep()
		cost := intercept.CalcCost(cd.Model, cd.InputTokens, cd.CacheReadInputTokens, cd.CacheCreationInputTokens, cd.OutputTokens)
		if err := p.db.SaveStep(p.sessionID, stepNum, cd, durationMs); err != nil {
			fmt.Printf("[tokenmon] erro ao salvar step: %v\n", err)
		}
		logStep(cd, cost, durationMs)
	}
}

// forwardRequest encaminha um request sem interceptação.
func forwardRequest(req *http.Request, client net.Conn, server net.Conn) {
	if err := req.Write(server); err != nil {
		return
	}
	serverBR := bufio.NewReader(server)
	resp, err := http.ReadResponse(serverBR, req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	resp.Write(client)
}
