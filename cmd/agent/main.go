package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

func main() {

	dry := flag.Bool("dry", false, "print docker command without running")
	dockerDesktop := new(false)
	if runtime.GOOS == "windows" {
		dockerDesktop = flag.Bool("docker-desktop", false, "Autostart Docker Desktop")
	}
	orbstack := new(false)
	if runtime.GOOS == "darwin" {
		orbstack = flag.Bool("orbstack", false, "Autostart OrbStack")
	}
	config := flag.String("llama-swap", "", "Autostart llama-swap using this config")
	proxy := flag.String("proxy", "", "Autostart proxy on 9931 to [host]:[port]")
	claudeProxy := flag.Bool("claude-proxy", false, "Autostart Claude subscription proxy on 9911")
	writableGit := flag.Bool("writable-git", false, "Allow write access to the .git folder (default: readonly)")
	noGit := flag.Bool("no-git", false, "Allow starting in a folder without git")

	flag.Parse()

	env := map[string]string{
		"ANTHROPIC_API_KEY":  "sk-not-a-real-key",
		"ANTHROPIC_BASE_URL": "http://host.docker.internal:9931",
	}

	wg := sync.WaitGroup{}
	if *proxy != "" && !isOpenApiV1Available() {
		fmt.Printf("Starting HTTP proxy :9931 to %s\n", *proxy)
		go proxyServer(*proxy)
	}

	if *claudeProxy {
		env["ANTHROPIC_BASE_URL"] = "http://host.docker.internal:9911"

		if !isClaudeProxyAvailable() {
			fmt.Println("Starting Claude proxy :9911...")
			go func() {
				if err := startClaudeProxy(); err != nil {
					fmt.Fprintf(os.Stderr, "Claude proxy stopped: %v\n", err)
				}
			}()
		}
	}

	if *config != "" && !isOpenApiV1Available() {
		fmt.Println("Starting llama-swap...")
		wg.Go(func() { startLlamaSwap(*config) })
	}

	if *dockerDesktop && !isDockerRunning() {
		fmt.Println("Starting Docker Desktop...")
		startDockerDesktop()
	}

	if *orbstack && !isDockerRunning() {
		fmt.Println("Starting OrbStack...")
		startOrbStack()
	}

	projectPath, err := os.Getwd()
	if err != nil {
		panic(err)
	}

	homeDir, _ := os.UserHomeDir()
	mountProject := homeDir == "" || !strings.EqualFold(filepath.Clean(projectPath), filepath.Clean(homeDir))

	if mountProject && !*noGit && !isInsideGitRepo(projectPath) {
		fmt.Fprintln(os.Stderr, "Error: not inside a git project. Add --no-git to continue.")
		os.Exit(1)
	}

	projectSlug := filepath.Base(projectPath)

	var mountPaths []string
	if mountProject {
		mountPaths = getMountPaths(projectPath)
	}

	invalid := regexp.MustCompile(`[^a-zA-Z0-9]`)
	volume := "agent_" + invalid.ReplaceAllString(projectSlug, "_")
	subdomain := strings.Trim(invalid.ReplaceAllString(projectSlug, "-"), "-")

	if len(mountPaths) != 0 && !*dry {
		joinedPaths := strings.Join(mountPaths, " ")
		prepareArgs := []string{
			"run", "--rm",
			"--mount", fmt.Sprintf("src=%s,destination=/mnt", volume),
			"--workdir", "/mnt",
			"alpine", "sh", "-c",
			fmt.Sprintf("mkdir -p %s && chown 1000:1000 %s", joinedPaths, joinedPaths),
		}
		runDocker(prepareArgs...)
	}

	runArgs := []string{
		"run",
		"--init",
		"--rm",
		"-it",
		"-P",
		"--user", "1000:1000",
	}

	if mountProject {
		runArgs = append(runArgs,
			fmt.Sprintf("--volume=%s:/app/%s", projectPath, projectSlug),
			"--workdir", fmt.Sprintf("/app/%s", projectSlug),
		)
	}

	runArgs = append(runArgs,
		fmt.Sprintf("--label=traefik.http.routers.%s.rule=Host(`%s.localhost`)", subdomain, subdomain),
		fmt.Sprintf("--label=traefik.http.routers.%s.service=%s", subdomain, subdomain),
		fmt.Sprintf("--label=traefik.http.services.%s.loadbalancer.server.port=5173", subdomain),

		fmt.Sprintf("--label=traefik.http.routers.%s-next.rule=Host(`%s.localhost`)", subdomain, subdomain),
		fmt.Sprintf("--label=traefik.http.routers.%s-next.entrypoints=next", subdomain),
		fmt.Sprintf("--label=traefik.http.routers.%s-next.service=%s-next", subdomain, subdomain),
		fmt.Sprintf("--label=traefik.http.services.%s-next.loadbalancer.server.port=3000", subdomain),

		fmt.Sprintf("--label=traefik.http.routers.%s-laravel.rule=Host(`%s.localhost`)", subdomain, subdomain),
		fmt.Sprintf("--label=traefik.http.routers.%s-laravel.entrypoints=laravel", subdomain),
		fmt.Sprintf("--label=traefik.http.routers.%s-laravel.service=%s-laravel", subdomain, subdomain),
		fmt.Sprintf("--label=traefik.http.services.%s-laravel.loadbalancer.server.port=8000", subdomain),
	)

	if runtime.GOOS == "linux" {
		runArgs = append(runArgs, "--add-host=host.docker.internal:host-gateway")
	}

	for _, path := range mountPaths {
		runArgs = append(runArgs,
			"--mount",
			fmt.Sprintf("type=volume,src=%s,volume-subpath=%s,destination=/app/%s/%s", volume, path, projectSlug, path),
		)
	}
	if mountProject && *noGit && isDir(filepath.Join(projectPath, ".git")) {
		fmt.Fprintln(os.Stderr, "Error: Use --no-git only when the folder doesn't have a .git folder.")
		os.Exit(1)
	}
	if mountProject && !*writableGit && isDir(filepath.Join(projectPath, ".git")) {
		runArgs = append(runArgs,
			"--mount",
			fmt.Sprintf("type=bind,src=%s,destination=/app/%s/.git,readonly", filepath.Join(projectPath, ".git"), projectSlug),
		)
	}

	command := flag.Args()
	if len(command) > 0 {
		env["TERM"] = "xterm-256color"
		env["COLORTERM"] = "truecolor"
	}
	envRegex := regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	for len(command) > 0 && envRegex.MatchString(command[0]) {
		key, value, _ := strings.Cut(command[0], "=")
		env[key] = value
		command = command[1:]
	}
	for key, value := range env {
		runArgs = append(runArgs, "--env", key+"="+value)
	}
	runArgs = append(runArgs, "agent")
	runArgs = append(runArgs, "/home/assistant/.config/init.sh")
	runArgs = append(runArgs, command...)

	if *dry {
		fmt.Println("docker " + strings.Join(runArgs, "\n  "))
	} else {
		runDocker(runArgs...)
	}
}

func getMountPaths(subpath string) []string {
	var mountPaths []string

	if _, err := os.Stat(filepath.Join(subpath, "package.json")); err == nil {
		mountPaths = append(mountPaths, "node_modules")
	}

	if _, err := os.Stat(filepath.Join(subpath, "composer.json")); err == nil {
		mountPaths = append(mountPaths, "vendor")
	}

	if _, err := os.Stat(filepath.Join(subpath, "package.json")); err == nil {
		deps, err := getDependencies(filepath.Join(subpath, "package.json"))
		if err == nil && slices.Contains(deps, "@sveltejs/kit") {
			mountPaths = append(mountPaths, ".svelte-kit")
		}
		if err == nil && slices.Contains(deps, "svelte-check") {
			mountPaths = append(mountPaths, ".svelte-check")
		}
	}

	if _, err := os.Stat(filepath.Join(subpath, "next.config.ts")); err == nil {
		mountPaths = append(mountPaths, ".next")
	}

	if isDir(filepath.Join(subpath, ".vite-hooks")) {
		mountPaths = append(mountPaths, ".vite-hooks/_")
	}

	if _, err := os.Stat(filepath.Join(subpath, "pyproject.toml")); err == nil {
		mountPaths = append(mountPaths, ".venv", "__pycache__")
	}

	blacklist := map[string]bool{
		"node_modules": true,
		"vendor":       true,
		"out":          true,
		"dist":         true,
		"build":        true,
	}

	filepath.WalkDir(subpath, func(path string, info fs.DirEntry, err error) error {
		if err != nil || !info.IsDir() {
			return nil
		}

		rel, err := filepath.Rel(subpath, path)
		if err != nil || rel == "." {
			return nil
		}

		name := info.Name()
		if blacklist[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return filepath.SkipDir
		}

		if _, err := os.Stat(filepath.Join(path, "package.json")); err == nil {
			relPath := strings.ReplaceAll(rel, string(filepath.Separator), "/")
			mountPaths = append(mountPaths, relPath+"/node_modules")
		}

		return nil
	})

	return mountPaths
}

func getDependencies(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var pkg struct {
		Dependencies     map[string]string `json:"dependencies"`
		DevDependencies  map[string]string `json:"devDependencies"`
		PeerDependencies map[string]string `json:"peerDependencies"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, err
	}

	names := []string{}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies, pkg.PeerDependencies} {
		for name := range deps {
			names = append(names, name)
		}
	}

	return names, nil
}

func runDocker(args ...string) {
	cmd := exec.Command("docker", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Docker command failed: %v\n", err)
		os.Exit(cmd.ProcessState.ExitCode())
	}

	if err := cmd.Wait(); err != nil {
		fmt.Fprintf(os.Stderr, "Docker command failed: %v\n", err)
		os.Exit(cmd.ProcessState.ExitCode())
	}
}

// proxy server, but no error handling, as that would pollute the tty docker session.
func proxyServer(target string) {
	proxy, err := net.Listen("tcp", ":9931")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to start proxy: %v\n", err)
		os.Exit(1)
	}
	for {
		conn, err := proxy.Accept()
		if err != nil {
			panic(err)
		}
		go func(client net.Conn) {
			defer client.Close()
			dialer := net.Dialer{Timeout: 10 * time.Second}
			server, err := dialer.Dial("tcp", target)
			if err != nil {
				return
			}
			defer server.Close()
			go func() {
				_, _ = io.Copy(server, client)
			}()
			_, _ = io.Copy(client, server)
		}(conn)
	}
}

func startLlamaSwap(config string) {
	cmd := exec.Command("llama-swap", "-watch-config", "-listen", ":9931", "-config", config)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to start llama-swap: %v\n", err)
		os.Exit(1)
	}
}

func isOpenApiV1Available() bool {
	resp, err := http.Get("http://localhost:9931/v1/models")
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == 200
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
	return resp.StatusCode == 200
}

func isDockerRunning() bool {
	cmd := exec.Command("docker", "info")
	return cmd.Run() == nil
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isInsideGitRepo(dir string) bool {
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	return cmd.Run() == nil
}

func startDockerDesktop() {
	cmd := exec.Command("powershell", "-Command", "Start-Process 'C:\\Program Files\\Docker\\Docker\\Docker Desktop.exe'")
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to start Docker Desktop: %v\n", err)
		os.Exit(1)
	}

	for !isDockerRunning() {
		time.Sleep(1 * time.Second)
	}
}

func startOrbStack() {
	cmd := exec.Command("open", "/Applications/OrbStack.app")
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to start OrbStack: %v\n", err)
		os.Exit(1)
	}

	for !isDockerRunning() {
		time.Sleep(1 * time.Second)
	}
}

func startClaudeProxy() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	target, _ := url.Parse("https://api.anthropic.com")
	proxy := &ClaudeProxy{
		credentialPath: filepath.Join(home, ".claude", ".credentials.json"),
		upstream: &httputil.ReverseProxy{
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(target)
				r.Out.Host = target.Host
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
			srv.Close()
		}
		return err
	}
}

type ClaudeProxy struct {
	upstream *httputil.ReverseProxy
	failed   chan error

	credentialPath        string
	credentialMutex       sync.Mutex
	credentialTime        time.Time
	credentialAccessToken string
	credentialExpiresAt   time.Time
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
