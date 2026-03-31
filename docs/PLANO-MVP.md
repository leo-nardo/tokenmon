# tokenmon — Plano do MVP

> Documento de referência. Define o que estamos construindo, por quê,
> o que o MVP entrega e como chegamos lá.

---

## O grande objetivo

**Dar ao desenvolvedor visibilidade completa do trabalho que fez com o Claude Code.**

Hoje, quando você usa o Claude Code para resolver um problema, você sabe o que pediu
e o que recebeu. Mas não sabe:

- Quanto isso custou em tokens e dinheiro
- Qual etapa foi mais cara e por quê
- Como o contexto cresceu ao longo da sessão
- Se poderia ter sido mais eficiente
- Quanto gastou essa semana, nesse projeto, nessa feature

O tokenmon responde tudo isso. Localmente, de forma automática, sem mudar
nada no seu fluxo de trabalho.

---

## O que o tokenmon faz

O tokenmon senta entre o seu CLI de IA e a API, observa cada requisição,
e constrói uma análise completa da sua sessão de trabalho.

Ele captura:
- **O que você pediu** — o prompt de cada etapa
- **O contexto que o Claude carregou** — quantos tokens de histórico
- **O que o Claude fez** — quais ferramentas usou (ler arquivo, editar, rodar comando)
- **O que o Claude respondeu** — a resposta de cada etapa
- **Quanto custou cada parte** — custo por etapa e total

E devolve isso como uma análise do seu trabalho:

```
Sessão: Implementar autenticação JWT — 14m 22s — $0.12

  Etapa  Ação                    Contexto   Output  Custo
  ──────────────────────────────────────────────────────────
  1      Você pediu o plano      3k         420tok  $0.007
  2      Leu 4 arquivos          7k         89tok   $0.012
  3      Escreveu auth.go        11k        650tok  $0.042
  4      Rodou os testes         13k        120tok  $0.018
  5      Corrigiu 2 erros        14k        310tok  $0.031
  6      Documentação final      15k        95tok   $0.014
  ──────────────────────────────────────────────────────────
  Total                                             $0.124
```

Isso é uma análise do seu trabalho. Não é telemetria. É sua.

---

## Por que armazenar o conteúdo das mensagens

Tudo fica local. O tokenmon não tem servidor, não tem conta, não tem nuvem.
Os dados ficam em `~/.tokenmon/` na sua máquina.

Armazenar o conteúdo das mensagens permite:

1. **Identificar a ação de cada etapa** — ao ver a mensagem do usuário e os
   tool_use calls, podemos descrever o que aconteceu em linguagem simples
   ("você pediu X", "Claude leu Y arquivos", "Claude editou Z")

2. **Análise de padrões ao longo do tempo** — quais tipos de tarefa consomem
   mais tokens? Você gasta mais com código novo ou com debug?

3. **Contexto para os insights** — "esta etapa foi cara porque o contexto tinha
   crescido para 14k tokens — você poderia ter iniciado uma nova sessão aqui"

4. **Histórico pesquisável** — encontrar uma sessão específica pelo que você pediu

O usuário pode desativar o armazenamento de conteúdo com `--no-content` se preferir
só os metadados. Mas por padrão, ficando local, faz todo sentido armazenar.

---

## Definição do MVP

O MVP é a versão mínima que já entrega valor real e pode ser publicada.

### Critérios de um bom MVP

- [ ] Funciona com um comando: `tokenmon claude`
- [ ] Não requer configuração manual (cert, proxy, env vars — tudo automático)
- [ ] Mostra resumo da sessão ao encerrar
- [ ] Salva histórico completo localmente
- [ ] `tokenmon show` lista sessões passadas
- [ ] `tokenmon show <id>` mostra análise por etapa de uma sessão
- [ ] Funciona no Linux e macOS
- [ ] Instalação em uma linha
- [ ] Binário único, zero dependências externas
- [ ] README com demo visual

### O que o MVP **não** precisa ter

- Suporte a outros providers (OpenAI, Gemini) — v0.3
- TUI interativa — v0.4
- Insights automáticos — v0.4
- Dashboard web — v1.0
- Alertas de budget — v0.5
- Suporte a Windows — v1.0

---

## Arquitetura do MVP em Go

### Fluxo completo

```
usuário digita: tokenmon claude

  tokenmon (processo pai)
    ├── gera CA local se não existir (~/.tokenmon/ca.pem)
    ├── inicia proxy local em background (porta dinâmica)
    ├── cria entrada de sessão no SQLite
    └── executa: claude (processo filho)
                  com HTTPS_PROXY=127.0.0.1:PORT
                  com NODE_EXTRA_CA_CERTS=~/.tokenmon/ca-cert.pem

  proxy (goroutine interna)
    ├── aceita CONNECT do Claude Code
    ├── faz TLS handshake com cert gerado on-the-fly
    ├── para api.anthropic.com/v1/messages:
    │     ├── captura request body (model, messages, tools)
    │     ├── encaminha para Anthropic
    │     ├── lê SSE chunk por chunk (com descompressão gzip)
    │     ├── extrai message_delta.usage
    │     ├── salva call no SQLite
    │     └── encaminha todos os chunks sem modificação
    └── para outros endpoints: tunela de forma transparente

  claude encerra (usuário Ctrl+C ou /exit)
    tokenmon imprime resumo da sessão e encerra o proxy
```

### Schema do banco de dados

```sql
-- Uma entrada por invocação de `tokenmon <cmd>`
CREATE TABLE sessions (
    id           TEXT PRIMARY KEY,  -- UUID
    started_at   TEXT NOT NULL,
    ended_at     TEXT,
    command      TEXT NOT NULL,     -- "claude", "cursor", etc.
    total_cost   REAL DEFAULT 0,
    total_steps  INTEGER DEFAULT 0
);

-- Uma entrada por chamada ao /v1/messages
CREATE TABLE steps (
    id                          TEXT PRIMARY KEY,  -- request_id da Anthropic
    session_id                  TEXT NOT NULL REFERENCES sessions(id),
    step_number                 INTEGER NOT NULL,  -- 1, 2, 3...
    started_at                  TEXT NOT NULL,
    duration_ms                 INTEGER,
    model                       TEXT NOT NULL,

    -- O que o usuário pediu nesta etapa (última user message)
    user_prompt                 TEXT,

    -- Ferramentas usadas (JSON array: [{name, input_summary}])
    tool_calls                  TEXT,

    -- Resposta do Claude (texto da resposta final)
    assistant_response          TEXT,

    -- Tokens
    input_tokens                INTEGER DEFAULT 0,
    cache_read_input_tokens     INTEGER DEFAULT 0,
    cache_creation_input_tokens INTEGER DEFAULT 0,
    output_tokens               INTEGER DEFAULT 0,

    -- Custo
    cost_usd                    REAL,

    -- Metadados
    stop_reason                 TEXT,
    context_size_tokens         INTEGER  -- input + cache_read + cache_creation
);
```

### Estrutura de diretórios do projeto Go

```
tokenmon/
  cmd/
    tokenmon/
      main.go              # CLI: tokenmon <cmd>, tokenmon show, etc.
  internal/
    cert/
      ca.go                # Gera e persiste CA local, assina certs por domínio
    proxy/
      proxy.go             # Servidor HTTP com suporte a CONNECT
      mitm.go              # TLS MITM: intercepta e re-encripta
      tunnel.go            # Tunelagem transparente (endpoints não-alvo)
    intercept/
      interceptor.go       # Decide o que interceptar vs. tunelar
      sse.go               # Parser de SSE com buffer e descompressão gzip
      anthropic.go         # Extrai tokens, prompt, tool_calls do payload Anthropic
    storage/
      db.go                # Inicialização e migrations do SQLite
      sessions.go          # CRUD de sessions
      steps.go             # CRUD de steps
    display/
      summary.go           # Resumo pós-sessão no terminal
      session.go           # tokenmon show <id>
      list.go              # tokenmon show (lista)
    runner/
      runner.go            # Executa o processo filho com env vars do proxy
  go.mod
  go.sum
  README.md
```

---

## O que capturamos de cada chamada

### Do request body

```json
{
  "model": "claude-sonnet-4-6",
  "messages": [
    ...histórico completo...,
    {
      "role": "user",
      "content": [
        {"type": "tool_result", ...},
        {"type": "text", "text": "ÚLTIMA MENSAGEM DO USUÁRIO"}
      ]
    }
  ],
  "tools": [...]
}
```

Extraímos:
- `model` — qual modelo foi usado nesta etapa
- Última `user message` com `type: "text"` → `user_prompt`
- Quantidade de mensagens no histórico → tamanho do contexto
- Blocos `tool_result` → quais ferramentas retornaram resultado (etapa anterior)

### Do stream SSE

Coletamos os `content_block_delta` para montar a resposta completa do Claude.
Coletamos `content_block_start` com `type: "tool_use"` para identificar tool calls.
Coletamos `message_delta.usage` para os tokens finais.

**Estrutura de um tool_use block:**
```json
{
  "type": "content_block_start",
  "content_block": {
    "type": "tool_use",
    "name": "Read",
    "input": {"file_path": "/src/auth.go"}
  }
}
```

Isso nos permite mostrar: *"Claude leu /src/auth.go"* em vez de apenas números.

### O que **não** armazenamos

- O histórico completo de mensagens anteriores (apenas o último prompt do usuário)
- Credenciais (API keys, tokens OAuth) — passam pelo proxy mas não são salvas
- Conteúdo de tool_result (resultados de ferramentas) — apenas o nome da ferramenta

---

## Plano de execução

### Etapa 1 — Setup do projeto Go (1 dia)

- [ ] `go mod init github.com/seu-usuario/tokenmon`
- [ ] Estrutura de diretórios
- [ ] Dependências: `modernc.org/sqlite`, `charmbracelet/lipgloss`
- [ ] Schema SQLite e migrations
- [ ] CLI básico com cobra ou flag stdlib

### Etapa 2 — Certificados e CA local (1 dia)

- [ ] Gerar CA root com `crypto/x509` e `crypto/tls`
- [ ] Persistir em `~/.tokenmon/ca.pem` e `~/.tokenmon/ca-cert.pem`
- [ ] Gerar certificado por domínio on-the-fly (cache em memória)
- [ ] Teste: curl confia no certificado gerado

### Etapa 3 — Proxy HTTP/CONNECT (2 dias)

- [ ] Servidor HTTP que aceita CONNECT tunnels
- [ ] Para domínios não-alvo: tunelagem transparente (connect e copia bytes)
- [ ] Para `api.anthropic.com`: TLS MITM
- [ ] Teste: curl através do proxy chega na Anthropic com 401

### Etapa 4 — Interceptação SSE + gzip (2 dias)

- [ ] Parser SSE que mantém buffer entre chunks
- [ ] Descompressão gzip por conexão com `compress/gzip` (gotcha crítico)
- [ ] Extração de `message_delta.usage`
- [ ] Extração de `user_prompt` do request body
- [ ] Extração de `tool_calls` do stream SSE
- [ ] Montagem da `assistant_response` completa
- [ ] Teste: executa claude através do proxy e verifica dados no SQLite

### Etapa 5 — Runner e integração (1 dia)

- [ ] Inicia proxy em goroutine com porta aleatória disponível
- [ ] Executa processo filho com `os/exec` e env vars injetadas
- [ ] Aguarda processo filho encerrar
- [ ] Encerra proxy e exibe resumo

### Etapa 6 — Display e CLI (1 dia)

- [ ] `tokenmon show` — lista sessões com data, comando, custo, etapas
- [ ] `tokenmon show <id>` — tabela de etapas com prompt, tools, tokens, custo
- [ ] Resumo pós-sessão no terminal (automático ao encerrar)
- [ ] Estilo com `lipgloss` (cores, bordas, tabelas)

### Etapa 7 — Polimento e publicação (1-2 dias)

- [ ] README com GIF de demo
- [ ] Script de instalação (`install.sh`)
- [ ] GitHub Actions para build multiplataforma (Linux amd64/arm64, macOS amd64/arm64)
- [ ] Releases no GitHub com binários
- [ ] `CONTRIBUTING.md` básico
- [ ] Testar instalação limpa do zero

**Total estimado: 9–11 dias de trabalho focado**

---

## Como o resumo de sessão vai aparecer

```
╭─────────────────────────────────────────────────────────────╮
│  tokenmon — Sessão encerrada                                │
╰─────────────────────────────────────────────────────────────╯

  Comando    claude
  Duração    14m 22s
  Etapas     6
  Custo      $0.124

  Etapa  Modelo    Prompt                        Tools         Tokens   Custo
  ───────────────────────────────────────────────────────────────────────────
  1      sonnet    "me dê um plano para..."      —             423tok   $0.007
  2      sonnet    [tool results]                Read×4        789tok   $0.012
  3      sonnet    [tool results]                Write×2       1.2ktok  $0.042
  4      sonnet    [tool results]                Bash×1        543tok   $0.018
  5      sonnet    "corrija os erros"            Read×2 Edit×2 980tok   $0.031
  6      sonnet    "adicione documentação"       Edit×1        398tok   $0.014
  ───────────────────────────────────────────────────────────────────────────
  Total                                                        4.3ktok  $0.124

  Contexto cresceu de 3k → 15k tokens ao longo da sessão.
  Cache cobriu 82% do input — economia de ~$0.31 vs. sem cache.
```

---

## Como o `tokenmon show <id>` vai aparecer

```
Sessão #a3f2 — 2026-03-31 14:08 — claude — $0.124
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

ETAPA 1 — claude-sonnet-4-6 — $0.007 — 2.1s
  Você: "me dê um plano para implementar autenticação JWT no projeto"
  Tools: —
  Contexto: 3,421 tokens (3k novo, 0 cache)
  Output: 423 tokens
  Claude: "Vou criar um plano em 4 etapas: 1. Criar middleware..."

ETAPA 2 — claude-sonnet-4-6 — $0.012 — 3.8s
  Você: [executou ferramentas]
  Tools: Read(auth.go), Read(main.go), Read(go.mod), Read(config.go)
  Contexto: 7,891 tokens (1.2k novo, 6.7k cache)
  Output: 89 tokens
  Claude: "Analisei os arquivos. O projeto usa gin e já tem..."

...
```

---

## Próximos passos imediatos

1. Criar repositório novo `tokenmon` no GitHub (separado da POC atual)
2. Inicializar projeto Go com a estrutura definida acima
3. Implementar na ordem das etapas do plano
4. A POC Python atual serve como referência de comportamento esperado

A POC em Python (este repositório) **não será descartada** — ela documenta
a descoberta do protocolo e serve como suite de testes de comportamento:
se a versão Go produz os mesmos dados no SQLite para as mesmas chamadas,
a implementação está correta.
