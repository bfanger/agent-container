package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type ClaudeProxy struct {
	upstream *httputil.ReverseProxy
	failed   chan error

	credentialPath        string
	credentialMutex       sync.Mutex
	credentialTime        time.Time
	credentialAccessToken string
	credentialExpiresAt   time.Time
}

func isClaudeProxyAvailable() bool {
	req, err := http.NewRequest(http.MethodGet, "http://localhost:9911/v1/models", nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-Api-Key", "sk-not-a-real-key")
	req.Header.Set("Anthropic-Version", "2023-06-01")
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func startClaudeProxy() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	proxy := &ClaudeProxy{
		credentialPath: filepath.Join(home, ".claude", ".credentials.json"),
		upstream: &httputil.ReverseProxy{
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(&url.URL{Scheme: "https", Host: "api.anthropic.com"})
			},
			FlushInterval: -1,
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				if errors.Is(err, context.Canceled) {
					return
				}
				fmt.Fprintf(os.Stderr, "claude proxy error: %v\n", err)
				w.WriteHeader(http.StatusBadGateway)
			},
		},
		failed: make(chan error, 1),
	}
	if _, err := proxy.token(); err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.Handle("POST /v1/messages", proxy)
	mux.Handle("POST /v1/messages/count_tokens", proxy)
	mux.Handle("GET /v1/models", proxy)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
	})

	srv := &http.Server{Addr: ":9911", Handler: mux}
	served := make(chan error, 1)
	go func() { served <- srv.ListenAndServe() }()

	select {
	case err := <-served:
		return err
	case err := <-proxy.failed:
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if srv.Shutdown(ctx) != nil {
			_ = srv.Close()
		}
		return err
	}
}

func (c *ClaudeProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Api-Key") == "sk-not-a-real-key" {
		token, err := c.token()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
			select {
			case c.failed <- err:
			default:
			}
			return
		}
		r = r.Clone(r.Context())
		r.Header.Del("X-Api-Key")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Add("Anthropic-Beta", "oauth-2025-04-20")
	}
	c.upstream.ServeHTTP(w, r)
}

func (c *ClaudeProxy) token() (string, error) {
	c.credentialMutex.Lock()
	defer c.credentialMutex.Unlock()

	if err := c.autoReload(); err != nil {
		return "", err
	}
	if time.Until(c.credentialExpiresAt) >= 5*time.Second {
		return c.credentialAccessToken, nil
	}

	if wait := time.Until(c.credentialExpiresAt.Add(5 * time.Second)); wait > 0 {
		time.Sleep(wait)

		if err := c.autoReload(); err != nil {
			return "", err
		}
		if time.Until(c.credentialExpiresAt) >= 5*time.Second {
			return c.credentialAccessToken, nil
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "-p", "ok",
		"--model", "haiku",
		"--tools", "",
		"--strict-mcp-config",
		"--disable-slash-commands",
		"--no-session-persistence",
	)
	cmd.Dir = os.TempDir()
	out, err := cmd.CombinedOutput()
	if err == nil {
		err = c.autoReload()
	}
	if err == nil && time.Until(c.credentialExpiresAt) < 5*time.Second {
		err = fmt.Errorf("token not renewed")
	}
	if err != nil {
		return "", fmt.Errorf("token refresh failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return c.credentialAccessToken, nil
}

func (c *ClaudeProxy) autoReload() error {
	info, err := os.Stat(c.credentialPath)
	if err != nil {
		return fmt.Errorf("reading credentials failed: %w", err)
	}
	if info.ModTime().Equal(c.credentialTime) {
		return nil
	}
	if err := c.load(); err != nil {
		return err
	}
	c.credentialTime = info.ModTime()
	return nil
}

func (c *ClaudeProxy) load() error {
	data, err := os.ReadFile(c.credentialPath)
	if err != nil {
		return fmt.Errorf("reading credentials failed: %w", err)
	}
	var file struct {
		ClaudeAiOauth struct {
			AccessToken string `json:"accessToken"`
			ExpiresAt   int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return fmt.Errorf("parsing credentials failed: %w", err)
	}
	token := strings.TrimSpace(file.ClaudeAiOauth.AccessToken)
	if token == "" {
		return fmt.Errorf("no access token in credentials")
	}
	if file.ClaudeAiOauth.ExpiresAt <= 0 {
		return fmt.Errorf("no expiry in credentials")
	}
	c.credentialAccessToken = token
	c.credentialExpiresAt = time.UnixMilli(file.ClaudeAiOauth.ExpiresAt)
	return nil
}
