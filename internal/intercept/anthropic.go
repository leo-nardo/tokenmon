package intercept

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CallData contém todos os dados extraídos de uma chamada ao /v1/messages.
type CallData struct {
	Model     string
	RequestID string

	// O que o usuário pediu nesta etapa (último texto do usuário)
	UserPrompt string
	// Ferramentas usadas: "Read(/src/main.go), Write(/src/auth.go)"
	ToolCalls string
	// Resposta completa do assistente
	AssistantResponse string

	// Tokens
	InputTokens             int
	CacheReadInputTokens    int
	CacheCreationInputTokens int
	OutputTokens            int

	StopReason string
}

// --- Extração do request ---

type anthropicRequest struct {
	Model    string            `json:"model"`
	Messages []anthropicMessage `json:"messages"`
}

type anthropicMessage struct {
	Role    string      `json:"role"`
	Content interface{} `json:"content"` // string ou []block
}

type contentBlock struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	ToolUseID string        `json:"tool_use_id"`
}

// ExtractFromRequest extrai model e último prompt do usuário do body do request.
func ExtractFromRequest(body []byte) (model, userPrompt string) {
	var req anthropicRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return "", ""
	}
	model = req.Model

	// Encontra a última mensagem do usuário com texto real
	for i := len(req.Messages) - 1; i >= 0; i-- {
		msg := req.Messages[i]
		if msg.Role != "user" {
			continue
		}
		text := extractTextFromContent(msg.Content)
		if text != "" {
			userPrompt = truncate(text, 300)
			return
		}
	}
	return
}

func extractTextFromContent(content interface{}) string {
	switch v := content.(type) {
	case string:
		return strings.TrimSpace(v)
	case []interface{}:
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				if m["type"] == "text" {
					if t, ok := m["text"].(string); ok && strings.TrimSpace(t) != "" {
						return strings.TrimSpace(t)
					}
				}
			}
		}
	}
	return ""
}

// --- Extração do stream SSE ---

// SSEState acumula dados do stream conforme eventos chegam.
type SSEState struct {
	Usage             *usageData
	StopReason        string
	AssistantResponse strings.Builder
	ToolCalls         []string // "Read(/path)", "Write(/path)", "Bash(cmd)"
}

type messageStartEvent struct {
	Type    string `json:"type"`
	Message struct {
		Model string    `json:"model"`
		Usage usageData `json:"usage"`
	} `json:"message"`
}

type messageDeltaEvent struct {
	Type  string `json:"type"`
	Delta struct {
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage usageData `json:"usage"`
}

type contentBlockStartEvent struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	ContentBlock struct {
		Type  string          `json:"type"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content_block"`
}

type contentBlockDeltaEvent struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	Delta struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"delta"`
}

type usageData struct {
	InputTokens             int `json:"input_tokens"`
	CacheReadInputTokens    int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	OutputTokens            int `json:"output_tokens"`
}

// ProcessEvent atualiza o estado SSE com o evento recebido.
func (s *SSEState) ProcessEvent(ev SSEEvent) {
	if ev.Data == "[DONE]" || ev.Data == "" {
		return
	}

	// Detecta o tipo sem deserializar tudo
	var base struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal([]byte(ev.Data), &base); err != nil {
		return
	}

	switch base.Type {
	case "message_start":
		// Captura input tokens e cache tokens (vêm no início do stream)
		var e messageStartEvent
		if err := json.Unmarshal([]byte(ev.Data), &e); err == nil {
			if s.Usage == nil {
				s.Usage = &usageData{}
			}
			s.Usage.InputTokens = e.Message.Usage.InputTokens
			s.Usage.CacheReadInputTokens = e.Message.Usage.CacheReadInputTokens
			s.Usage.CacheCreationInputTokens = e.Message.Usage.CacheCreationInputTokens
		}

	case "message_delta":
		// Captura output tokens e stop reason (vêm no final do stream)
		var e messageDeltaEvent
		if err := json.Unmarshal([]byte(ev.Data), &e); err == nil {
			if s.Usage == nil {
				s.Usage = &usageData{}
			}
			s.Usage.OutputTokens = e.Usage.OutputTokens
			s.StopReason = e.Delta.StopReason
		}

	case "content_block_start":
		var e contentBlockStartEvent
		if err := json.Unmarshal([]byte(ev.Data), &e); err == nil {
			if e.ContentBlock.Type == "tool_use" {
				summary := toolCallSummary(e.ContentBlock.Name, e.ContentBlock.Input)
				s.ToolCalls = append(s.ToolCalls, summary)
			}
		}

	case "content_block_delta":
		var e contentBlockDeltaEvent
		if err := json.Unmarshal([]byte(ev.Data), &e); err == nil {
			if e.Delta.Type == "text_delta" {
				s.AssistantResponse.WriteString(e.Delta.Text)
			}
		}
	}
}

// ToCallData converte o estado acumulado em CallData final.
func (s *SSEState) ToCallData(model, userPrompt, requestID string) *CallData {
	if s.Usage == nil {
		return nil
	}

	cd := &CallData{
		Model:                    model,
		RequestID:                requestID,
		UserPrompt:               userPrompt,
		AssistantResponse:        truncate(s.AssistantResponse.String(), 500),
		StopReason:               s.StopReason,
		InputTokens:              s.Usage.InputTokens,
		CacheReadInputTokens:     s.Usage.CacheReadInputTokens,
		CacheCreationInputTokens: s.Usage.CacheCreationInputTokens,
		OutputTokens:             s.Usage.OutputTokens,
	}

	if len(s.ToolCalls) > 0 {
		cd.ToolCalls = strings.Join(s.ToolCalls, ", ")
	}

	return cd
}

// toolCallSummary gera um resumo legível de um tool_use.
// Ex: "Read(/src/main.go)", "Bash(ls -la)", "Write(/src/auth.go)"
func toolCallSummary(name string, inputRaw json.RawMessage) string {
	if len(inputRaw) == 0 {
		return name
	}
	var input map[string]interface{}
	if err := json.Unmarshal(inputRaw, &input); err != nil {
		return name
	}

	// Tenta extrair o argumento principal de cada ferramenta
	for _, key := range []string{"file_path", "path", "command", "pattern", "query"} {
		if v, ok := input[key]; ok {
			return name + "(" + truncate(fmt.Sprint(v), 60) + ")"
		}
	}
	return name
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	// Remove system-reminder e outros tags de contexto que poluem o prompt
	if idx := strings.Index(s, "<system-reminder>"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

// Pricing calcula o custo em USD de uma chamada.
var modelPrices = []struct {
	prefix string
	input, cacheRead, cacheWrite, output float64
}{
	{"claude-opus",   15.00, 1.50, 18.75, 75.00},
	{"claude-sonnet", 3.00,  0.30, 3.75,  15.00},
	{"claude-haiku",  0.80,  0.08, 1.00,  4.00},
}

// CalcCost calcula custo em USD. Retorna -1 se o modelo não for reconhecido.
func CalcCost(model string, inp, cacheR, cacheC, out int) float64 {
	m := strings.ToLower(model)
	for _, p := range modelPrices {
		if strings.Contains(m, p.prefix) {
			return float64(inp)*p.input/1e6 +
				float64(cacheR)*p.cacheRead/1e6 +
				float64(cacheC)*p.cacheWrite/1e6 +
				float64(out)*p.output/1e6
		}
	}
	return -1
}
