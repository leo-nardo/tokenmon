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

var crlf = []byte("\r\n")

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

	// Lê o body inteiro (necessário para extrair model/prompt)
	var reqBody []byte
	if req.Body != nil {
		var err error
		reqBody, err = io.ReadAll(req.Body)
		if err != nil {
			forwardRequest(req, client, server)
			return
		}
		req.Body = io.NopCloser(bytes.NewReader(reqBody))
		req.ContentLength = int64(len(reqBody))
	}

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
	defer resp.Body.Close()

	// Captura o request-id e encoding do response
	requestID := resp.Header.Get("request-id")
	encoding := resp.Header.Get("Content-Encoding")

	// Determina se a resposta usa chunked transfer (SSE sempre usa)
	isChunked := len(resp.TransferEncoding) > 0 && resp.TransferEncoding[0] == "chunked"

	// Escreve apenas os headers do response para o cliente
	// (o body é encaminhado manualmente abaixo, com chunked re-encoding)
	writeRespHeaders(client, resp)

	// Lê o body em chunks: encaminha ao cliente com chunked encoding e parseia SSE
	sseState := &intercept.SSEState{}
	parser := intercept.NewSSEParser(encoding)

	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			// Re-codifica como chunked para o cliente (se o original era chunked)
			if isChunked {
				fmt.Fprintf(client, "%x\r\n", n)
				client.Write(chunk)
				client.Write(crlf)
			} else {
				client.Write(chunk)
			}
			// Parseia o SSE para extração de tokens
			events := parser.Feed(chunk)
			for _, ev := range events {
				sseState.ProcessEvent(ev)
			}
		}
		if readErr != nil {
			break
		}
	}

	// Finaliza o chunked encoding e o parser
	if isChunked {
		client.Write([]byte("0\r\n\r\n"))
	}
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

// writeRespHeaders escreve apenas a linha de status e os headers do response para o cliente.
// Transfer-Encoding é restaurado manualmente (Go remove do resp.Header ao parsear).
func writeRespHeaders(w io.Writer, resp *http.Response) {
	proto := resp.Proto
	if proto == "" {
		proto = "HTTP/1.1"
	}
	fmt.Fprintf(w, "%s %s\r\n", proto, resp.Status)
	if len(resp.TransferEncoding) > 0 {
		fmt.Fprintf(w, "Transfer-Encoding: %s\r\n", strings.Join(resp.TransferEncoding, ", "))
	}
	resp.Header.Write(w)
	fmt.Fprintf(w, "\r\n")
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
