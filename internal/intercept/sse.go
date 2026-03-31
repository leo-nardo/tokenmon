// Package intercept parseia streams SSE da API da Anthropic.
package intercept

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
)

// SSEParser mantém estado entre chunks de um mesmo stream SSE.
// Necessário porque chunks podem chegar no meio de um evento.
type SSEParser struct {
	buf        strings.Builder
	decomp     io.ReadCloser   // gzip decompressor (nil se sem compressão)
	decompPipe *io.PipeWriter  // pipe para alimentar o decompressor
}

// NewSSEParser cria um parser para o encoding dado ("gzip", "deflate" ou "").
func NewSSEParser(encoding string) *SSEParser {
	p := &SSEParser{}

	switch {
	case strings.Contains(encoding, "gzip"):
		pr, pw := io.Pipe()
		p.decompPipe = pw
		// Inicia gzip reader no pipe — vai bloquear até dados chegarem
		go func() {
			gz, err := gzip.NewReader(pr)
			if err != nil {
				pr.CloseWithError(err)
				return
			}
			p.decomp = gz
		}()
		// Dá tempo para o goroutine iniciar o gzip.NewReader
		// (na prática o primeiro chunk resolve isso)
	}

	return p
}

// Feed recebe um chunk cru (possivelmente comprimido) e retorna eventos SSE completos.
// O chunk original não é modificado — deve ser encaminhado ao cliente como está.
func (p *SSEParser) Feed(chunk []byte) []SSEEvent {
	if len(chunk) == 0 {
		return p.flush()
	}

	var text string

	if p.decompPipe != nil {
		// Alimenta o pipe e lê o decomprimido
		p.decompPipe.Write(chunk)
		text = p.readDecompressed()
	} else {
		text = string(chunk)
	}

	return p.parse(text)
}

// Close finaliza o parser e retorna eventos restantes.
func (p *SSEParser) Close() []SSEEvent {
	if p.decompPipe != nil {
		p.decompPipe.Close()
		if p.decomp != nil {
			remaining := p.readDecompressed()
			if remaining != "" {
				return p.parse(remaining)
			}
		}
	}
	return p.flush()
}

// readDecompressed lê todos os bytes disponíveis no decompressor sem bloquear.
func (p *SSEParser) readDecompressed() string {
	if p.decomp == nil {
		return ""
	}
	var out bytes.Buffer
	buf := make([]byte, 4096)
	for {
		n, err := p.decomp.Read(buf)
		if n > 0 {
			out.Write(buf[:n])
		}
		if err != nil {
			break
		}
	}
	return out.String()
}

// parse extrai eventos SSE completos do buffer.
func (p *SSEParser) parse(text string) []SSEEvent {
	p.buf.WriteString(text)
	return p.extractEvents()
}

func (p *SSEParser) flush() []SSEEvent {
	return p.extractEvents()
}

// extractEvents drena o buffer e retorna eventos terminados com \n\n.
func (p *SSEParser) extractEvents() []SSEEvent {
	content := p.buf.String()
	var events []SSEEvent

	for {
		idx := strings.Index(content, "\n\n")
		if idx < 0 {
			break
		}
		block := content[:idx]
		content = content[idx+2:]

		ev := parseEventBlock(block)
		if ev != nil {
			events = append(events, *ev)
		}
	}

	p.buf.Reset()
	p.buf.WriteString(content)

	return events
}

// SSEEvent representa um evento SSE com tipo e dados.
type SSEEvent struct {
	Type string
	Data string
}

func parseEventBlock(block string) *SSEEvent {
	var ev SSEEvent
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "event:") {
			ev.Type = strings.TrimSpace(line[6:])
		} else if strings.HasPrefix(line, "data:") {
			ev.Data = strings.TrimSpace(line[5:])
		}
	}
	if ev.Data == "" {
		return nil
	}
	return &ev
}
