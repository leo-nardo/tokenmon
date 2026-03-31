# tokenmon — Visão de Produto

## O problema

Quem usa CLIs de IA (Claude Code, Cursor, Copilot, etc.) não sabe:
- Quanto está gastando em tempo real
- Quanto custou cada tarefa específica
- Se o modelo escolhido foi o mais econômico para aquela tarefa
- Como o consumo cresce ao longo de uma sessão

A fatura só aparece no fim do mês. Não existe contexto para decisão.

## A proposta

**tokenmon** é um monitor de tokens transparente para CLIs de IA.

Funciona localmente, sem alterar nenhuma ferramenta, sem enviar dados para fora,
e responde a pergunta mais simples: **"quanto custou fazer isso?"**

---

## Princípios do produto

### 1. Zero fricção
O usuário não precisa saber que existe um proxy, um certificado, ou variáveis de ambiente.
Um comando só. Tudo o mais é automático.

```bash
tokenmon claude
```

### 2. Transparência total
O tokenmon não modifica, bloqueia ou atrasa nenhuma requisição.
Apenas observa. A experiência com o Claude (ou qualquer CLI) é idêntica.

### 3. Local first
Todos os dados ficam na máquina do usuário (`~/.tokenmon/`).
Nenhum dado é enviado para servidores do tokenmon ou de terceiros.
O produto pode funcionar completamente offline após instalado.

### 4. Insights que importam
Não mostramos métricas técnicas brutas.
Respondemos perguntas reais de quem usa IA no dia a dia.

---

## UX ideal — como o usuário experimenta

### Instalação (uma vez)
```bash
curl -fsSL get.tokenmon.dev/install | sh
```

### Uso diário
```bash
tokenmon claude
```
Abre o Claude normalmente. Ao sair:
```
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
  Sessão encerrada — 8m 23s
  Modelo    : claude-sonnet-4-6
  4 etapas  : leitura → análise → edição → verificação
  Custo     : $0.0421
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
```

### Análise de uma sessão
```bash
tokenmon show
```
```
Sessão de hoje — 3 sessões | $0.18 total

  #1  08:14  Refatoração do módulo auth       $0.04  6 etapas
  #2  10:32  Debug do parser SSE              $0.09  12 etapas
  #3  15:08  Documentação do projeto          $0.05  4 etapas
```

### Análise de uma tarefa específica
```bash
tokenmon show 2
```
```
Sessão #2 — Debug do parser SSE — $0.09 total

  Etapa  Modelo    Contexto   Output  Custo    Duração  Ação
  ─────────────────────────────────────────────────────────────
  1      sonnet    3k tokens  45tok   $0.007   2.1s     Leitura de arquivos
  2      sonnet    8k tokens  210tok  $0.014   4.8s     Análise do problema
  3      haiku     2k tokens  15tok   $0.001   0.8s     Verificação de quota
  4      sonnet    9k tokens  380tok  $0.029   9.2s     Implementação da fix
  5      sonnet    12k tokens 55tok   $0.008   3.1s     Rodou testes
  ...
```

Isso responde exatamente: **quanto gastei por etapa, e o contexto cresceu como**.

---

## A análise que realmente importa

### O que queremos saber

1. **Custo total da sessão** — quanto custou resolver esse problema?
2. **Custo por etapa** — qual parte foi mais cara?
3. **Crescimento do contexto** — o input cresce a cada etapa (o Claude carrega o histórico todo)
4. **Eficiência do cache** — quanto do contexto já estava cacheado (barato) vs. recalculado (caro)?
5. **Qual modelo foi usado em cada etapa** — o Claude escolhe haiku para tarefas simples automaticamente?

### Como extraímos isso

Cada chamada a `/v1/messages` já nos dá:
- `input_tokens` — tokens de contexto não-cacheados desta etapa
- `cache_read_input_tokens` — tokens de contexto vindos do cache (contexto anterior)
- `output_tokens` — tokens gerados nesta etapa
- `stop_reason` — `end_turn` (resposta), `tool_use` (usou ferramenta), `max_tokens` (cortou)

**O crescimento do contexto é visível:** o `cache_read_input_tokens` cresce a cada etapa
porque o histórico da conversa vai ficando maior e sendo cacheado.

**A "etapa" é cada chamada separada** ao `/v1/messages` dentro de uma sessão.
Uma sessão do Claude Code pode ter 5–20 chamadas dependendo da complexidade da tarefa.

### O que ainda não sabemos (e queremos saber)

Hoje capturamos **quantos** tokens foram usados, mas não **o que** foi enviado.
O request body contém o array `messages` completo — poderíamos extrair:
- O último `user message` (o que o usuário pediu nesta etapa)
- O número de mensagens no contexto (tamanho histórico)
- Quais ferramentas foram chamadas (`tool_use` blocks)

Isso permitiria mostrar algo como:
> "Etapa 4: você pediu 'implemente a fix'. Claude usou Read (3x), Edit (2x), Bash (1x). Custou $0.029."

---

## Segurança — como o tokenmon funciona e por que é seguro

### O que o tokenmon faz

O tokenmon cria um **proxy HTTPS local** que fica entre o Claude Code e a internet.
Todas as requisições passam por `127.0.0.1:17342` antes de chegar à Anthropic.

Para isso funcionar com HTTPS, o proxy precisa "ver" o conteúdo das requisições.
Isso é feito com uma técnica chamada **MITM (Man-in-the-Middle) local** —
o mesmo mecanismo que ferramentas de desenvolvimento como Charles Proxy,
Fiddler e mitmproxy usam há anos para debug.

### O que acontece com suas credenciais

Suas credenciais (API key, OAuth token) **passam pelo proxy** — mas o tokenmon
**não as armazena em nenhum momento**. O banco SQLite local contém apenas:
- Modelo usado
- Contagens de tokens
- Custo calculado
- Timestamps

Nenhuma credencial, nenhum conteúdo de mensagem, nenhum dado de identidade.

### Verificação técnica

O banco de dados (`~/.tokenmon/tokenmon.db`) pode ser inspecionado a qualquer momento:
```bash
sqlite3 ~/.tokenmon/tokenmon.db ".schema"
sqlite3 ~/.tokenmon/tokenmon.db "SELECT * FROM calls LIMIT 5"
```
Você verá apenas contagens e metadados. Nunca o conteúdo das mensagens.

O código do tokenmon é open source. Qualquer pessoa pode auditar exatamente
o que é capturado e o que é descartado.

### O certificado CA local

O tokenmon gera um Certificate Authority (CA) local em `~/.tokenmon/ca.pem`.
- A chave privada **nunca sai da sua máquina**
- O certificado é usado apenas para assinar certs temporários para domínios interceptados
- O tokenmon usa `NODE_EXTRA_CA_CERTS` para que o Claude Code confie nesse CA
  **sem modificar** o keystore do sistema operacional
- Ao desinstalar o tokenmon, o CA some junto

### Resumo de segurança

| O que o tokenmon faz | O que o tokenmon NÃO faz |
|---|---|
| Observa tokens e custo | Armazena credenciais |
| Cria proxy local | Envia dados para servidores externos |
| Gera CA local temporário | Modifica o keystore do sistema |
| Salva metadados em SQLite local | Salva conteúdo de mensagens |
| Funciona só em localhost | Intercepta outras aplicações |

---

## Decisões técnicas — por que Go

| Critério | Python atual | Go (v2) |
|---|---|---|
| Distribuição | Requer Python + pip + mitmproxy | Binário único, zero dependências |
| Setup do usuário | 7 passos manuais | 1 comando |
| Cross-platform | Difícil | Nativo (compile uma vez) |
| Proxy MITM | Usa mitmproxy como dependência | Implementado no próprio binário |
| TUI | Limitado | Bubble Tea (Charm.sh) — referência de qualidade |
| Performance | Aceitável | Excelente para proxy de baixa latência |
| Distribuição | pip, script | brew, scoop, apt, curl \| sh |

### Bibliotecas Go planejadas

| Lib | Uso |
|---|---|
| `crypto/tls` + `crypto/x509` | Geração do CA e certs MITM |
| `net/http` + `net/http/httputil` | Proxy HTTP/HTTPS |
| `compress/gzip` | Descompressão dos chunks SSE (gotcha crítico) |
| `modernc.org/sqlite` | SQLite puro Go (sem CGO) |
| `github.com/charmbracelet/bubbletea` | TUI interativa |
| `github.com/charmbracelet/lipgloss` | Estilo do terminal |

---

## Roadmap

### v0.1 — MVP (foco total)
- [ ] `tokenmon <cmd>` inicia qualquer CLI com proxy transparente
- [ ] Gera CA local automaticamente
- [ ] Intercepta e parseia SSE com descompressão gzip
- [ ] Salva em SQLite local
- [ ] Mostra resumo da sessão ao encerrar
- [ ] Funciona no Linux e macOS
- [ ] Binário único

### v0.2 — Análise de sessão
- [ ] `tokenmon show` — lista sessões
- [ ] `tokenmon show <id>` — detalha etapas de uma sessão
- [ ] Crescimento do contexto por etapa
- [ ] Identificação da ação por etapa (qual tool_use foi chamado)

### v0.3 — Multi-AI
- [ ] Suporte a OpenAI (`api.openai.com/v1/chat/completions`)
- [ ] Suporte a Gemini (`generativelanguage.googleapis.com`)
- [ ] Detecção automática do provider pelo endpoint

### v0.4 — Insights
- [ ] "Esta sessão ficou 40% mais cara que a média"
- [ ] "Etapa 4 consumiu 60% do custo total — considere dividir a tarefa"
- [ ] "Você está em 78% do seu limite semanal"

### v0.5 — Exportação e compartilhamento
- [ ] `tokenmon export --format csv`
- [ ] Alertas de budget configuráveis
- [ ] Relatório semanal automático

### v1.0 — Produto completo
- [ ] TUI interativa com histórico navegável
- [ ] Dashboard web local opcional
- [ ] Plugin para outros editores (VS Code extension)
- [ ] Suporte a Windows

---

## Contribuições da comunidade (open source)

O tokenmon será open source. Áreas onde a comunidade pode contribuir:

- **Novos providers de IA** — adicionar parsers para outras APIs
- **Novos CLIs** — testar e validar com Cursor, Copilot, Cody, etc.
- **Plataformas** — testar e corrigir para Windows, diferentes distros Linux
- **Tabela de preços** — manter os preços atualizados por provider
- **Exportadores** — novos formatos de exportação (Grafana, Datadog, etc.)
- **Análises** — novos tipos de insight e métricas

### Estrutura do repositório Go (planejada)

```
tokenmon/
  cmd/
    tokenmon/
      main.go           # entry point
  internal/
    proxy/
      proxy.go          # HTTP proxy com suporte a CONNECT
      mitm.go           # geração de certs e interceptação TLS
      interceptor.go    # parse SSE, extração de tokens
    storage/
      db.go             # SQLite schema e queries
      migrations.go     # migrations de schema
    providers/
      anthropic.go      # parser específico da Anthropic
      openai.go         # parser OpenAI (v0.3)
      gemini.go         # parser Gemini (v0.3)
    ui/
      summary.go        # resumo pós-sessão
      session.go        # visualização de sessão
      tui.go            # TUI interativa (v0.3+)
    cert/
      ca.go             # geração e gestão do CA local
  docs/
  go.mod
  go.sum
```
