// Package runner executa o processo filho com o proxy configurado.
package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// Run executa cmd com args, injetando as env vars do proxy.
// Bloqueia até o processo encerrar. Retorna o exit code.
func Run(cmd string, args []string, proxyAddr, caCertPath string) (int, error) {
	proxyURL := "http://" + proxyAddr

	// Herda o ambiente atual e adiciona/sobrescreve as vars do proxy
	env := os.Environ()
	env = setenv(env, "HTTPS_PROXY", proxyURL)
	env = setenv(env, "HTTP_PROXY", proxyURL)
	env = setenv(env, "SSL_CERT_FILE", caCertPath)
	env = setenv(env, "NODE_EXTRA_CA_CERTS", caCertPath)
	// Garante que o processo filho não herda variáveis de proxy anteriores
	env = setenv(env, "NO_PROXY", "")
	env = setenv(env, "no_proxy", "")

	c := exec.Command(cmd, args...)
	c.Env = env
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr

	// Repassa sinais para o processo filho
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := c.Start(); err != nil {
		return 1, fmt.Errorf("iniciar %s: %w", cmd, err)
	}

	// Goroutine que mata o filho se o contexto cancelar
	go func() {
		<-ctx.Done()
		if c.Process != nil {
			c.Process.Signal(syscall.SIGTERM)
		}
	}()

	err := c.Wait()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode(), nil
		}
		return 1, err
	}
	return 0, nil
}

// setenv define ou substitui uma variável no slice de environment.
func setenv(env []string, key, val string) []string {
	prefix := key + "="
	for i, e := range env {
		if len(e) >= len(prefix) && e[:len(prefix)] == prefix {
			env[i] = key + "=" + val
			return env
		}
	}
	return append(env, key+"="+val)
}
