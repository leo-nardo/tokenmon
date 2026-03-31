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
	buf    strings.Builder
	raw    []byte // para gzip: acumula bytes comprimidos
	isGzip bool
}

// NewSSEParser cria um parser para o encoding dado ("gzip" ou "").
func NewSSEParser(encoding string) *SSEParser {
	return &SSEParser{isGzip: strings.Contains(encoding, "gzip")}
}

// Feed recebe um chunk cru (possivelmente comprimido) e retorna eventos SSE completos.
// Para gzip: acumula bytes; eventos só chegam no Close().
// Para plain text: retorna eventos imediatamente.
// O chunk original não é modificado — deve ser encaminhado ao cliente como está.
func (p *SSEParser) Feed(chunk []byte) []SSEEvent {
	if len(chunk) == 0 {
		return nil
	}
	if p.isGzip {
		p.raw = append(p.raw, chunk...)
		return nil
	}
	p.buf.WriteString(string(chunk))
	return p.extractEvents()
}

// Close finaliza o parser, descomprime gzip se necessário, e retorna eventos restantes.
func (p *SSEParser) Close() []SSEEvent {
	if p.isGzip && len(p.raw) > 0 {
		gz, err := gzip.NewReader(bytes.NewReader(p.raw))
		if err != nil {
			return nil
		}
		defer gz.Close()
		data, err := io.ReadAll(gz)
		if err != nil {
			return nil
		}
		p.buf.WriteString(string(data))
		p.raw = nil
	}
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
