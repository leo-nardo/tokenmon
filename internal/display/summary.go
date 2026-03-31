// Package display renderiza a UI no terminal.
package display

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tokenmon/tokenmon/internal/storage"
)

const (
	colReset  = "\033[0m"
	colBold   = "\033[1m"
	colDim    = "\033[2m"
	colGreen  = "\033[32m"
	colYellow = "\033[33m"
	colCyan   = "\033[36m"
	colGray   = "\033[90m"
)

// PrintSessionSummary imprime o resumo da sessão ao encerrar.
func PrintSessionSummary(session *storage.Session, steps []storage.Step) {
	if len(steps) == 0 {
		fmt.Println("\n" + colDim + "[tokenmon] Nenhuma chamada interceptada nesta sessão." + colReset)
		return
	}

	duration := ""
	if session.EndedAt != nil {
		d := session.EndedAt.Sub(session.StartedAt)
		duration = formatDuration(d)
	}

	fmt.Println()
	fmt.Println(colBold + "  ╭─────────────────────────────────────────────────────────╮" + colReset)
	fmt.Println(colBold + "  │  tokenmon — Sessão encerrada                            │" + colReset)
	fmt.Println(colBold + "  ╰─────────────────────────────────────────────────────────╯" + colReset)
	fmt.Println()
	fmt.Printf("  Comando    %s%s%s\n", colCyan, session.Command, colReset)
	if duration != "" {
		fmt.Printf("  Duração    %s\n", duration)
	}
	fmt.Printf("  Etapas     %d\n", len(steps))
	fmt.Printf("  Custo      %s$%.4f%s\n", colGreen, session.TotalCost, colReset)
	fmt.Println()

	// Tabela de etapas
	header := fmt.Sprintf("  %-4s  %-18s  %-28s  %-20s  %7s  %6s",
		"Etapa", "Modelo", "Prompt", "Ferramentas", "Tokens", "Custo")
	fmt.Println(colBold + header + colReset)
	fmt.Println("  " + strings.Repeat("─", utf8.RuneCountInString(header)-2))

	for _, s := range steps {
		model := truncDisplay(s.Model, 18)

		// Padding aplicado antes das cores — ANSI codes inflam a contagem de runes
		var promptFmt string
		if s.UserPrompt == "" {
			promptFmt = colGray + fmt.Sprintf("%-28s", "[tool results]") + colReset
		} else {
			promptFmt = fmt.Sprintf("%-28s", truncDisplay(s.UserPrompt, 28))
		}

		var toolsFmt string
		if s.ToolCalls == "" {
			toolsFmt = colGray + fmt.Sprintf("%-20s", "—") + colReset
		} else {
			toolsFmt = fmt.Sprintf("%-20s", truncDisplay(s.ToolCalls, 20))
		}

		totalTok := s.InputTokens + s.CacheReadInputTokens + s.CacheCreationInputTokens + s.OutputTokens

		fmt.Printf("  %-4d  %-18s  %s  %s  %7s  %s$%.4f%s\n",
			s.StepNumber,
			model,
			promptFmt,
			toolsFmt,
			formatTokens(totalTok),
			colGreen, s.CostUSD, colReset,
		)
	}

	fmt.Println()

	// Insight de cache
	var totalInput, totalCacheRead int
	for _, s := range steps {
		totalInput += s.InputTokens
		totalCacheRead += s.CacheReadInputTokens
	}
	effectiveInput := totalInput + totalCacheRead
	if effectiveInput > 0 {
		cachePct := float64(totalCacheRead) / float64(effectiveInput) * 100
		fmt.Printf("  %sCache cobriu %.0f%% do input%s", colDim, cachePct, colReset)
		if cachePct > 0 {
			savedCost := float64(totalCacheRead) * 2.70 / 1e6 // diferença sonnet: $3.00 - $0.30
			fmt.Printf(" — economia estimada de $%.4f", savedCost)
		}
		fmt.Println()
	}

	fmt.Printf("  %sID da sessão: %s%s\n", colGray, session.ID[:8], colReset)
	fmt.Println()
}

// PrintSessionList imprime a lista de sessões.
func PrintSessionList(sessions []storage.Session) {
	if len(sessions) == 0 {
		fmt.Println("Nenhuma sessão encontrada.")
		return
	}

	fmt.Println()
	header := fmt.Sprintf("  %-8s  %-16s  %-10s  %6s  %7s  %6s",
		"ID", "Data", "Duração", "Etapas", "Tokens", "Custo")
	fmt.Println(colBold + header + colReset)
	fmt.Println("  " + strings.Repeat("─", 60))

	for _, s := range sessions {
		dur := "—"
		if s.EndedAt != nil {
			dur = formatDuration(s.EndedAt.Sub(s.StartedAt))
		}
		fmt.Printf("  %-8s  %-16s  %-10s  %6d  %7s  %s$%.4f%s\n",
			s.ID[:8],
			s.StartedAt.Format("02/01 15:04"),
			dur,
			s.TotalSteps,
			"—",
			colGreen, s.TotalCost, colReset,
		)
	}
	fmt.Println()
}

// PrintSessionDetail imprime o detalhe de uma sessão com etapas expandidas.
func PrintSessionDetail(session *storage.Session, steps []storage.Step) {
	dur := "em andamento"
	if session.EndedAt != nil {
		dur = formatDuration(session.EndedAt.Sub(session.StartedAt))
	}

	fmt.Printf("\n%sSessão %s%s — %s — %s — %s$%.4f%s\n",
		colBold, session.ID[:8], colReset,
		session.StartedAt.Format("02/01/2006 15:04"),
		dur,
		colGreen, session.TotalCost, colReset,
	)
	fmt.Println(strings.Repeat("━", 60))

	for _, s := range steps {
		totalTok := s.InputTokens + s.CacheReadInputTokens + s.CacheCreationInputTokens + s.OutputTokens
		cost := intercept_CalcCostDisplay(s.CostUSD)

		fmt.Printf("\n%sETAPA %d%s — %s — %s — %dms\n",
			colBold, s.StepNumber, colReset,
			s.Model, cost, s.DurationMs,
		)

		if s.UserPrompt != "" {
			fmt.Printf("  %sVocê:%s %s\n", colCyan, colReset, s.UserPrompt)
		} else {
			fmt.Printf("  %s[continuação de ferramentas]%s\n", colGray, colReset)
		}

		if s.ToolCalls != "" {
			fmt.Printf("  %sFerramentas:%s %s\n", colYellow, colReset, s.ToolCalls)
		}

		fmt.Printf("  %sContexto:%s %s tokens (%d novo, %d cache, %d criando)\n",
			colDim, colReset,
			formatTokens(s.ContextSizeTokens),
			s.InputTokens, s.CacheReadInputTokens, s.CacheCreationInputTokens,
		)
		fmt.Printf("  %sOutput:%s %s tokens\n", colDim, colReset, formatTokens(s.OutputTokens))

		if s.AssistantResponse != "" {
			resp := truncDisplay(s.AssistantResponse, 120)
			fmt.Printf("  %sClaude:%s %s\n", colGray, colReset, resp)
		}

		_ = totalTok
	}
	fmt.Println()
}

func formatTokens(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%d", n)
}

func formatDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	m := int(d.Minutes())
	s := int(d.Seconds()) % 60
	if s == 0 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dm%ds", m, s)
}

func truncDisplay(s string, max int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

// intercept_CalcCostDisplay formata o custo para display.
func intercept_CalcCostDisplay(cost float64) string {
	if cost < 0 {
		return colGray + "?" + colReset
	}
	return fmt.Sprintf("%s$%.4f%s", colGreen, cost, colReset)
}
