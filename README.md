# tokenmon

Monitor de tokens e custos para CLIs de IA, especialmente o Claude Code.

## Como funciona

O tokenmon age como um **proxy HTTPS local com MITM** (Man-in-the-Middle). Ao envolver qualquer CLI de IA com o `tokenmon`, ele:

1. Sobe um proxy HTTP local em uma porta aleatória
2. Gera e instala um certificado CA local (armazenado em `~/.tokenmon/`)
3. Configura as variáveis de ambiente do processo filho (`HTTPS_PROXY`, `SSL_CERT_FILE`) para que o tráfego passe pelo proxy
4. Intercepta as chamadas HTTPS para `api.anthropic.com`
5. Lê o stream SSE da resposta para extrair tokens, ferramentas usadas e custo
6. Persiste tudo em um banco SQLite local (`~/.tokenmon/tokenmon.db`)
7. Exibe um resumo no terminal ao encerrar a sessão

Todo tráfego para outros hosts é tunelado de forma transparente, sem inspeção.

## Instalação

```bash
git clone https://github.com/tokenmon/tokenmon
cd tokenmon-go
go install ./cmd/tokenmon
```

## Uso

```bash
# Executa um CLI com monitoramento ativo
tokenmon claude

# Lista as últimas 20 sessões
tokenmon show

# Detalha as etapas de uma sessão (aceita prefixo do ID)
tokenmon show a3f2
```

## O que é monitorado

Por chamada à API (`/v1/messages`), o tokenmon captura:

| Campo | Descrição |
|---|---|
| Modelo | Ex: `claude-sonnet-4-6` |
| Prompt | Último texto enviado pelo usuário (truncado em 300 chars) |
| Ferramentas | `Read(/src/main.go)`, `Write(/auth.go)`, `Bash(ls -la)` etc. |
| Tokens de entrada | Tokens novos no contexto |
| Cache read | Tokens lidos do cache de prompt |
| Cache creation | Tokens gravados no cache |
| Tokens de saída | Tokens gerados pelo modelo |
| Custo (USD) | Calculado com base na tabela de preços do modelo |
| Duração | Tempo de resposta em ms |
| Stop reason | `end_turn`, `tool_use` etc. |

## Tabela de preços usada

| Modelo | Input | Cache read | Cache write | Output |
|---|---|---|---|---|
| claude-opus | $15,00/M | $1,50/M | $18,75/M | $75,00/M |
| claude-sonnet | $3,00/M | $0,30/M | $3,75/M | $15,00/M |
| claude-haiku | $0,80/M | $0,08/M | $1,00/M | $4,00/M |

## Exemplo de saída

```
  ╭─────────────────────────────────────────────────────────╮
  │  tokenmon — Sessão encerrada                            │
  ╰─────────────────────────────────────────────────────────╯

  Comando    claude
  Duração    4m32s
  Etapas     7
  Custo      $0.0842

  Etapa  Modelo               Prompt                         Ferramentas           Tokens    Custo
  ─────────────────────────────────────────────────────────────────────────────────────────────────
  1      claude-sonnet-4-6    adiciona autenticação JWT       —                     12.3k   $0.0124
  2      claude-sonnet-4-6    [tool results]                  Read(src/auth.go)     38.1k   $0.0312
  ...

  Cache cobriu 71% do input — economia estimada de $0.0187
  ID da sessão: a3f2b1c8
```

## Arquitetura

```
cmd/tokenmon/        — entrypoint e comandos (run, show)
internal/
  cert/              — geração e carregamento da CA local
  proxy/             — servidor proxy TCP com CONNECT/MITM
  intercept/         — parsing do request Anthropic e do stream SSE
  storage/           — banco SQLite (sessions + steps)
  display/           — renderização no terminal
  runner/            — execução do processo filho com env configurado
```

## Dados locais

Todos os dados ficam em `~/.tokenmon/`:

- `tokenmon.db` — banco SQLite com histórico de sessões e etapas
- `ca.crt` / `ca.key` — certificado CA local usado pelo MITM
