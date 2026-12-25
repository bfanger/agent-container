package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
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
	"time"
)

func main() {
	config := Config{DockerImage: "agent"}

	flag.Bool("dry", config.Dry, "print docker command without running")
	if runtime.GOOS == "windows" {
		flag.Bool("docker-desktop", config.DockerDesktop, "Autostart Docker Desktop")
	}
	if runtime.GOOS == "darwin" {
		flag.Bool("orbstack", config.Orbstack, "Autostart OrbStack")
	}
	flag.String("llama-swap", config.LlamaSwap, "Autostart llama-swap using this config")
	flag.String("proxy", config.Proxy, "Autostart http proxy on 9931. format: host:port")
	flag.Bool("claude-proxy", config.ClaudeProxy, "Autostart Claude subscription proxy on 9911")
	flag.Bool("writable-git", config.WritableGit, "Allow write access to the .git folder (default: readonly)")
	flag.Bool("no-git", config.NoGit, "Allow starting in a folder without git")
	flag.String("harness", config.Harness, "Run this command in Herdr at start up (example: pi)")
	flag.String("docker-image", config.DockerImage, "Docker image to run")
	configFile := flag.String("config", "", "Load options from config file. (default: ~/.agent-container.json)")
	noConfig := flag.Bool("no-config", false, "Skip config file")
	flag.Parse()

	homeDir, _ := os.UserHomeDir()
	file := *configFile
	if file == "" && !*noConfig && homeDir != "" {
		file = filepath.Join(homeDir, ".agent-container.json")
	}
	if file != "" {
		err := config.applyConfigJSON(file)
		isOptional := *configFile == ""
		if err != nil && (!isOptional || !errors.Is(err, fs.ErrNotExist)) {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	}
	config.applyFlags(flag.CommandLine)

	projectPath, err := os.Getwd()
	if err != nil {
		panic(err)
	}

	mountProject := homeDir == "" || !strings.EqualFold(filepath.Clean(projectPath), filepath.Clean(homeDir))

	if mountProject && !config.NoGit && !isInsideGitRepo(projectPath) {
		fmt.Fprintln(os.Stderr, "Error: not inside a git project. Add --no-git to continue.")
		os.Exit(1)
	}

	if mountProject && config.NoGit && isDir(filepath.Join(projectPath, ".git")) {
		fmt.Fprintln(os.Stderr, "Error: Use --no-git only when the folder doesn't have a .git folder.")
		os.Exit(1)
	}

	env := map[string]string{
		"ANTHROPIC_API_KEY":  "sk-not-a-real-key",
		"ANTHROPIC_BASE_URL": "http://host.docker.internal:9931",
	}

	if config.ClaudeProxy {
		env["ANTHROPIC_BASE_URL"] = "http://host.docker.internal:9911"
	}

	if !config.Dry {
		// With a command, only its output should be printed.
		startServices(config, len(flag.Args()) > 0)
	}

	projectSlug := filepath.Base(projectPath)

	var mountPaths []string
	if mountProject {
		mountPaths = getMountPaths(projectPath)
	}

	invalid := regexp.MustCompile(`[^a-zA-Z0-9]`)
	// The hash prevents projects with the same folder name from sharing a volume.
	hash := sha256.Sum256([]byte(projectPath))
	volume := fmt.Sprintf("agent_%s_%x", invalid.ReplaceAllString(projectSlug, "_"), hash[:4])
	subdomain := strings.Trim(invalid.ReplaceAllString(projectSlug, "-"), "-")

	if len(mountPaths) != 0 && !config.Dry {
		prepareArgs := []string{
			"run", "--rm",
			"--mount", fmt.Sprintf("src=%s,destination=/mnt", volume),
			"--workdir", "/mnt",
			"alpine", "sh", "-c",
			`mkdir -p -- "$@" && chown 1000:1000 -- "$@"`, "sh",
		}
		runDocker(append(prepareArgs, mountPaths...)...)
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
	if mountProject && !config.WritableGit && isDir(filepath.Join(projectPath, ".git")) {
		runArgs = append(runArgs,
			"--mount",
			fmt.Sprintf("type=bind,src=%s,destination=/app/%s/.git,readonly", filepath.Join(projectPath, ".git"), projectSlug),
		)
	}

	if config.Harness != "" {
		env["INIT_HERDR"] = config.Harness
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
	runArgs = append(runArgs, config.DockerImage)
	runArgs = append(runArgs, "/home/assistant/.config/init.sh")
	runArgs = append(runArgs, command...)

	if config.Dry {
		fmt.Println("docker " + strings.Join(runArgs, "\n  "))
	} else {
		runDocker(runArgs...)
	}
}

// startServices starts the configured services that are not running yet.
func startServices(config Config, quiet bool) {
	logf := func(format string, args ...any) {
		if !quiet {
			fmt.Printf(format, args...)
		}
	}
	if config.Proxy != "" && !isOpenApiV1Available() {
		logf("Starting HTTP proxy :9931 to %s\n", config.Proxy)
		go proxyServer(config.Proxy)
	}

	if config.ClaudeProxy && !isClaudeProxyAvailable() {
		logf("Starting Claude proxy :9911...\n")
		go func() {
			if err := startClaudeProxy(); err != nil {
				fmt.Fprintf(os.Stderr, "Claude proxy stopped: %v\n", err)
			}
		}()
	}

	if config.LlamaSwap != "" && !isOpenApiV1Available() {
		logf("Starting llama-swap...\n")
		startLlamaSwap(config.LlamaSwap)
	}

	if runtime.GOOS == "windows" && config.DockerDesktop && !isDockerRunning() {
		logf("Starting Docker Desktop...\n")
		startDockerDesktop()
	}

	if runtime.GOOS == "darwin" && config.Orbstack && !isDockerRunning() {
		logf("Starting OrbStack...\n")
		startOrbStack()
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

	_ = filepath.WalkDir(subpath, func(path string, info fs.DirEntry, err error) error {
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

// proxy server, but errors are swallowed, as they would pollute the tty docker session.
func proxyServer(target string) {
	proxy := &httputil.ReverseProxy{
		Rewrite:       func(r *httputil.ProxyRequest) { r.SetURL(&url.URL{Scheme: "http", Host: target}) },
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	if err := http.ListenAndServe(":9931", proxy); err != nil {
		fmt.Fprintf(os.Stderr, "failed to start proxy: %v\n", err)
		os.Exit(1)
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
	return resp.StatusCode == http.StatusOK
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
