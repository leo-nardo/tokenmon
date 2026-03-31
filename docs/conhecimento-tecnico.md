# Conhecimento Técnico — Como o tokenmon funciona

Este documento registra tudo que foi descoberto durante as Fases 1 e 2,
para servir de base para a reescrita em Go.

---

## 1. O protocolo da Anthropic (Claude Code)

### Runtime

O Claude Code é um binário **Bun** (não Node.js puro), mas emula a API do Node.js.
Respeita as variáveis de ambiente padrão de proxy:
- `HTTPS_PROXY=http://127.0.0.1:PORT`
- `HTTP_PROXY=http://127.0.0.1:PORT`
- `SSL_CERT_FILE=/caminho/para/ca.pem`
- `NODE_EXTRA_CA_CERTS=/caminho/para/ca.pem`

Ambas (`SSL_CERT_FILE` e `NODE_EXTRA_CA_CERTS`) são necessárias para que
o Bun confie no certificado MITM.

### Sequência de requisições por sessão

Ao iniciar, o Claude Code faz estas chamadas (em ordem):

| # | Endpoint | Método | Finalidade |
|---|---|---|---|
| 1 | `api.anthropic.com/api/eval/sdk-*` | POST | Feature flags do SDK |
| 2 | `api.anthropic.com/api/oauth/account/settings` | GET | Config da conta |
| 3 | `api.anthropic.com/api/claude_code_grove` | GET | Feature flags |
| 4 | `api.anthropic.com/api/claude_cli/bootstrap` | GET | Bootstrap da sessão |
| 5 | `api.anthropic.com/api/claude_code_penguin_mode` | GET | Feature flag |
| 6 | `api.anthropic.com/mcp-registry/v0/servers` | GET | MCP registry |
| 7 | `api.anthropic.com/v1/mcp_servers` | GET | MCP servers do usuário |
| 8 | **`api.anthropic.com/v1/messages?beta=true`** | **POST** | **LLM — endpoint principal** |
| 9 | `storage.googleapis.com/claude-code-dist-*` | GET | Verifica versão do CLI |
| 10 | `api.anthropic.com/api/event_logging/v2/batch` | POST | Telemetria interna |
| 11 | `http-intake.logs.us5.datadoghq.com/api/v2/logs` | POST | Logs Datadog |

**Relevante para o tokenmon:** apenas o endpoint `8` (`/v1/messages`).
Todos os outros podem ser tunelados de forma transparente sem inspeção.

### Endpoint principal: POST /v1/messages

**Request headers relevantes:**
```
Authorization: Bearer sk-ant-oat01-...
anthropic-version: 2023-06-01
anthropic-beta: oauth-2025-04-20,interleaved-thinking-2025-05-14,...
X-Claude-Code-Session-Id: <uuid>          ← identifica a sessão
x-client-request-id: <uuid>              ← identifica a chamada
User-Agent: claude-cli/2.1.88 (external, cli)
Content-Type: application/json
```

**Request body (JSON):**
```json
{
  "model": "claude-sonnet-4-6",
  "max_tokens": 32000,
  "stream": true,
  "messages": [
    {"role": "user", "content": [...]},
    {"role": "assistant", "content": "..."},
    ...
  ],
  "system": [...],
  "tools": [...],
  "metadata": {
    "user_id": "{\"device_id\":\"...\",\"account_uuid\":\"...\",\"session_id\":\"...\"}"
  }
}
```

**Response headers relevantes:**
```
Content-Type: text/event-stream
Content-Encoding: gzip               ← IMPORTANTE: resposta é gzip
Transfer-Encoding: chunked
request-id: req_...                  ← ID único da chamada na Anthropic
anthropic-ratelimit-unified-*        ← dados de rate limit / quota
```

---

## 2. Formato do stream SSE

A resposta chega em Server-Sent Events (SSE), formato:
```
data: <JSON>\n\n
```

### Eventos em ordem de aparição:

**`message_start`** — primeiro evento, contém uso inicial:
```json
{
  "type": "message_start",
  "message": {
    "id": "msg_...",
    "model": "claude-sonnet-4-6",
    "usage": {
      "input_tokens": 3,
      "cache_creation_input_tokens": 5404,
      "cache_read_input_tokens": 11133,
      "output_tokens": 1
    }
  }
}
```

**`content_block_start`** — início de um bloco de conteúdo (texto ou tool_use)

**`content_block_delta`** — chunks de texto gerado (N eventos):
```json
{"type": "content_block_delta", "delta": {"type": "text_delta", "text": "trecho"}}
```

**`content_block_stop`** — fim do bloco

**`message_delta`** — **FONTE DEFINITIVA dos tokens** (último antes do fim):
```json
{
  "type": "message_delta",
  "delta": {
    "stop_reason": "end_turn",
    "stop_sequence": null
  },
  "usage": {
    "input_tokens": 3,
    "cache_creation_input_tokens": 5404,
    "cache_read_input_tokens": 11133,
    "output_tokens": 670
  },
  "context_management": {"applied_edits": []}
}
```

**`message_stop`** — fim do stream

### Regra: usar sempre `message_delta.usage` para contagem final.
O `message_start.usage.output_tokens` é estimativa inicial, não o valor final.

---

## 3. Problema do gzip em modo streaming (critical gotcha)

**Problema:** O mitmproxy em modo streaming (`flow.response.stream = callable`)
**não descomprime** o `Content-Encoding: gzip`. Os chunks chegam como bytes
gzip crus. Tentar fazer `decode("utf-8")` em bytes gzip retorna lixo silenciosamente.

**Sintoma:** O proxy intercepta as chamadas (mostra `Streaming response`),
mas o parser SSE não encontra nenhum `message_delta` e o banco fica vazio.

**Solução:** Criar um `zlib.decompressobj` por flow, mantendo estado entre chunks.
O handler descomprime cada chunk antes de parsear o SSE, mas encaminha o
chunk original (comprimido) para o cliente — transparência total.

```python
# gzip: MAX_WBITS | 16
# deflate: MAX_WBITS
decomp = zlib.decompressobj(zlib.MAX_WBITS | 16)

def handler(chunk: bytes) -> bytes:
    if chunk:
        decoded = decomp.decompress(chunk)
        parse_sse(decoded)
    else:  # b"" = fim do stream
        remaining = decomp.flush()
        if remaining:
            parse_sse(remaining)
        finalize()
    return chunk  # encaminha original
```

**Em Go:** usar `compress/gzip` com `io.Pipe` ou buffer por conexão.

---

## 4. API de streaming do mitmproxy 12.x

Em mitmproxy 12.x (Python), a interface de streaming é:

```python
# No hook responseheaders:
flow.response.stream = callable

# O callable tem assinatura:
def handler(chunk: bytes) -> bytes | list[bytes]:
    ...
```

- Chamado com cada chunk de dados do servidor
- Chamado com `b""` ao final do stream (sinal de EOF)
- Retornar `b""` no final = sem dados adicionais ao cliente (correto)
- O hook `response` ainda é chamado após o stream, mas `flow.response.content` estará vazio

**Em Go:** A lógica equivalente será implementada diretamente no proxy HTTP/CONNECT
sem dependência de bibliotecas de proxy de terceiros.

---

## 5. Certificado MITM

O mitmproxy gera um CA (Certificate Authority) local em `~/.mitmproxy/`:
- `mitmproxy-ca.pem` — CA com chave privada (para assinar certs de domínios)
- `mitmproxy-ca-cert.pem` — Apenas o certificado público (para o cliente confiar)

Para cada domínio interceptado, o proxy gera dinamicamente um certificado
assinado pelo CA local. O cliente precisa confiar no CA para aceitar esses certs.

**Em Go:** O tokenmon gerará seu próprio CA em `~/.tokenmon/ca.pem`.
A chave privada NUNCA sai da máquina. O certificado público é confiado
automaticamente via `NODE_EXTRA_CA_CERTS` (sem tocar no keystore do sistema).

---

## 6. Estrutura dos dados capturados

### Por chamada a /v1/messages:

| Campo | Fonte | Descrição |
|---|---|---|
| `request_id` | Response header `request-id` | ID da chamada na Anthropic |
| `session_id` | Request header `X-Claude-Code-Session-Id` | Agrupa chamadas de uma sessão |
| `model` | Request body `model` | Modelo usado |
| `input_tokens` | `message_delta.usage.input_tokens` | Tokens de input não-cacheados |
| `cache_read_input_tokens` | `message_delta.usage` | Tokens lidos do cache (10x mais barato) |
| `cache_creation_input_tokens` | `message_delta.usage` | Tokens criando cache (1.25x mais caro) |
| `output_tokens` | `message_delta.usage.output_tokens` | Tokens gerados |
| `stop_reason` | `message_delta.delta.stop_reason` | `end_turn`, `tool_use`, `max_tokens` |
| `duration_ms` | Medido localmente | Tempo do primeiro byte ao fim do stream |

### Campos potencialmente úteis (não capturados ainda):

| Campo | Fonte | Utilidade |
|---|---|---|
| Número de mensagens | `len(request.messages)` | Tamanho do contexto em mensagens |
| Número de tool_calls | Contar `tool_use` blocks | Quantas ferramentas foram usadas |
| Modelo do pensamento | `thinking` block no SSE | Se usou extended thinking |
| Rate limit restante | Response header `anthropic-ratelimit-*` | Monitorar quota |

---

## 7. Dados de custo (Anthropic, março 2026)

| Modelo | Input/MTok | Cache Read/MTok | Cache Write/MTok | Output/MTok |
|---|---|---|---|---|
| claude-opus-4-6 | $15.00 | $1.50 | $18.75 | $75.00 |
| claude-sonnet-4-6 | $3.00 | $0.30 | $3.75 | $15.00 |
| claude-haiku-4-5 | $0.80 | $0.08 | $1.00 | $4.00 |

**Observação real:** Em uma sessão típica do Claude Code, 80%+ dos input tokens
vêm de `cache_read`, que é 10x mais barato. O custo efetivo é muito menor
do que parece olhando só para `input_tokens`.

---

## 8. Chamada de "quota check"

Antes de cada sessão, o Claude Code faz uma chamada especial:
```json
{
  "model": "claude-haiku-4-5-20251001",
  "max_tokens": 1,
  "messages": [{"role": "user", "content": "quota"}]
}
```
Custo: desprezível (~$0.000001). Serve para verificar se a conta tem créditos.
O response header `anthropic-ratelimit-unified-7d-utilization` indica % do limite semanal usado.

---

## 9. Outros endpoints observados (não-LLM)

- **Datadog** (`http-intake.logs.us5.datadoghq.com`): logs de telemetria interna do Claude Code
- **GitHub** (`raw.githubusercontent.com`): verificação de versão/config
- **Storage Google** (`storage.googleapis.com`): versão do binário do Claude Code
- **downloads.claude.ai**: plugins do Claude Code

Estes endpoints podem falhar silenciosamente sem afetar o funcionamento.
O tokenmon não precisa inspecionar nenhum deles — apenas tunela de forma transparente.
