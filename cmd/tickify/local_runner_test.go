package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func setupLocalRunner(t *testing.T) (projectDir string, binDir string) {
	t.Helper()
	projectDir = t.TempDir()
	scriptDir := filepath.Join(projectDir, "scripts")
	binDir = filepath.Join(projectDir, "bin")
	distDir := filepath.Join(projectDir, "internal", "server", "web", "dist")
	nodeModulesDir := filepath.Join(projectDir, "web", "node_modules")
	for _, dir := range []string{scriptDir, binDir, distDir, nodeModulesDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	source, err := os.ReadFile("../../scripts/run-local.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(scriptDir, "run-local.sh")
	if err := os.WriteFile(script, source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<html></html>\n"), 0600); err != nil {
		t.Fatal(err)
	}

	fakeGo := `#!/bin/sh
set -eu
if [ "${1:-}" = "build" ] && [ "${2:-}" = "-ldflags" ] && [ "${4:-}" = "-o" ] && [ $# -eq 6 ] && [ "${6:-}" = "./cmd/tickify" ]; then
	if [ -n "${FAKE_GO_BUILD_LOG:-}" ]; then
		printf '%s\n' "$3" >> "$FAKE_GO_BUILD_LOG"
	fi
	out=$5
	mkdir -p "$(dirname -- "$out")"
	cat > "$out" <<'EOF'
#!/bin/sh
set -eu
mode=${FAKE_GO_MODE:-print}
if [ "$mode" = "sleep" ]; then
	spid=''
	trap 'if [ -n "$spid" ]; then kill -TERM "$spid" 2>/dev/null || true; fi; if [ -n "${FAKE_GO_STOP_FILE:-}" ]; then printf stopped > "$FAKE_GO_STOP_FILE"; fi; exit 0' TERM
	if [ -n "${FAKE_GO_START_FILE:-}" ]; then printf started > "$FAKE_GO_START_FILE"; fi
	sleep 30 &
	spid=$!
	wait "$spid"
	exit 0
fi
if [ "$mode" = "fail" ]; then
	if [ -n "${FAKE_GO_START_FILE:-}" ]; then printf started > "$FAKE_GO_START_FILE"; fi
	exit 42
fi
printf '%s|%s|%s|%s|%s|%s|%s|%s|%s' "$PWD" "${ENABLE_EMBEDDED_DASHBOARD:-}" "${HOST:-}" "${PORT:-}" "${DATA_DIR:-}" "${LOG_LEVEL:-}" "${ADMIN_PASSWORD:-}" "${SECRET_KEY:-}" "$*"
EOF
	chmod 0700 "$out"
	exit 0
fi
printf 'unexpected go invocation: %s\n' "$*" >&2
exit 99
`
	if err := os.WriteFile(filepath.Join(binDir, "go"), []byte(fakeGo), 0700); err != nil {
		t.Fatal(err)
	}

	fakeNPM := `#!/bin/sh
set -eu
if [ -n "${FAKE_NPM_LOG:-}" ]; then
	printf '%s\n' "$*" >> "$FAKE_NPM_LOG"
fi
case "$*" in
	"--prefix web run build")
		if [ "${FAKE_NPM_BUILD_CREATE_DIST:-}" = "1" ]; then
			mkdir -p internal/server/web/dist
			printf '<html></html>\n' > internal/server/web/dist/index.html
		fi
		exit 0
		;;
	"--prefix web run dev")
		if [ "${FAKE_NPM_MODE:-}" = "fail" ]; then
			exit 17
		fi
		spid=''
		trap 'if [ -n "$spid" ]; then kill -TERM "$spid" 2>/dev/null || true; fi; if [ -n "${FAKE_NPM_STOP_FILE:-}" ]; then printf stopped > "$FAKE_NPM_STOP_FILE"; fi; exit 0' TERM
		if [ -n "${FAKE_NPM_START_FILE:-}" ]; then printf started > "$FAKE_NPM_START_FILE"; fi
		sleep 30 &
		spid=$!
		wait "$spid"
		exit 0
		;;
	*)
		printf 'unexpected npm invocation: %s\n' "$*" >&2
		exit 98
		;;
esac
`
	if err := os.WriteFile(filepath.Join(binDir, "npm"), []byte(fakeNPM), 0700); err != nil {
		t.Fatal(err)
	}
	return projectDir, binDir
}

func cleanRunnerEnv(binDir string, extra ...string) []string {
	blocked := map[string]bool{
		"PATH":                      true,
		"HOST":                      true,
		"PORT":                      true,
		"DATA_DIR":                  true,
		"ENABLE_EMBEDDED_DASHBOARD": true,
		"ENABLE_LIVE_DEV_SERVER":    true,
		"LIVE_DEV_SERVER_PORT":      true,
		"LOG_LEVEL":                 true,
		"ADMIN_PASSWORD":            true,
		"SECRET_KEY":                true,
		"ENV_FILE":                  true,
	}
	var env []string
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || blocked[key] {
			continue
		}
		env = append(env, entry)
	}
	env = append(env, "PATH="+binDir+":"+os.Getenv("PATH"))
	env = append(env, extra...)
	return env
}

func writeEnvFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func waitForFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for file %s", path)
}

func TestLocalRunnerLoadsEnvironment(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	envFile := "ENABLE_EMBEDDED_DASHBOARD=true\nHOST=127.0.0.1\nPORT=9191\nDATA_DIR=./.local/data\nLOG_LEVEL=info\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n"
	writeEnvFile(t, filepath.Join(projectDir, ".env"), envFile)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
	cmd.Dir = t.TempDir() // The runner must locate the project from its own path.
	cmd.Env = cleanRunnerEnv(binDir)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("local runner did not exit within 3 seconds: %v", ctx.Err())
	}
	if err != nil {
		t.Fatalf("run local script: %v\n%s", err, output)
	}
	want := strings.Join([]string{
		projectDir,
		"true",
		"127.0.0.1",
		"9191",
		"./.local/data",
		"info",
		"test-pass",
		"0123456789abcdef0123456789abcdef",
		"",
	}, "|")
	if string(output) != want {
		t.Fatalf("runner output = %q, want %q", output, want)
	}
}

func TestLocalRunnerRequiresEnvironmentFile(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
	cmd.Env = cleanRunnerEnv(binDir)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("local runner did not exit within 3 seconds: %v", ctx.Err())
	}
	if err == nil || !strings.Contains(string(output), "Missing .env") {
		t.Fatalf("runner error = %v, output = %q, want missing file error", err, output)
	}
}

func TestLocalRunnerEnvOverridePrecedence(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	envFile := strings.Join([]string{
		"HOST=127.0.0.1",
		"HOST=127.0.0.2",
		"PORT=8080",
		"DATA_DIR=./.local/data",
		"LOG_LEVEL=info",
		"ENABLE_EMBEDDED_DASHBOARD=true",
		"ADMIN_PASSWORD=test-pass",
		"SECRET_KEY=0123456789abcdef0123456789abcdef",
		"",
	}, "\n")
	writeEnvFile(t, filepath.Join(projectDir, ".env"), envFile)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
	cmd.Env = cleanRunnerEnv(binDir, "PORT=9999", "LOG_LEVEL=debug")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run local script: %v\n%s", err, output)
	}
	want := strings.Join([]string{
		projectDir,
		"true",
		"127.0.0.2",
		"9999",
		"./.local/data",
		"debug",
		"test-pass",
		"0123456789abcdef0123456789abcdef",
		"",
	}, "|")
	if string(output) != want {
		t.Fatalf("runner output = %q, want %q", output, want)
	}
}

func TestLocalRunnerSafeEnvParsing(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	pwnedFile := filepath.Join(projectDir, "pwned")
	envFile := strings.Join([]string{
		"# Comment line\r",
		"export HOST=127.0.0.1\r",
		"PORT=8080\r",
		"DATA_DIR=./.local/data\r",
		"ENABLE_EMBEDDED_DASHBOARD=true\r",
		"LOG_LEVEL=info\r",
		"ADMIN_PASSWORD='$(touch " + pwnedFile + ");echo#bad'\r",
		"SECRET_KEY=\"$HOME & 0123456789abcdef0123456789\"\r",
		"",
	}, "\n")
	writeEnvFile(t, filepath.Join(projectDir, ".env"), envFile)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
	cmd.Env = cleanRunnerEnv(binDir)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run local script: %v\n%s", err, output)
	}
	if _, statErr := os.Stat(pwnedFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("shell command inside .env was executed: %v", statErr)
	}
	want := strings.Join([]string{
		projectDir,
		"true",
		"127.0.0.1",
		"8080",
		"./.local/data",
		"info",
		"$(touch " + pwnedFile + ");echo#bad",
		"$HOME & 0123456789abcdef0123456789",
		"",
	}, "|")
	if string(output) != want {
		t.Fatalf("runner output = %q, want %q", output, want)
	}
}

func TestLocalRunnerRejectsPlaceholderCredentials(t *testing.T) {
	cases := []struct {
		name    string
		envFile string
	}{
		{
			name:    "placeholder admin password",
			envFile: "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nADMIN_PASSWORD=replace_with_a_strong_password\nSECRET_KEY=0123456789abcdef0123456789abcdef\n",
		},
		{
			name:    "placeholder secret key",
			envFile: "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nADMIN_PASSWORD=test-pass\nSECRET_KEY=replace_with_a_random_secret_at_least_32_characters\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			projectDir, binDir := setupLocalRunner(t)
			writeEnvFile(t, filepath.Join(projectDir, ".env"), tc.envFile)

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
			cmd.Env = cleanRunnerEnv(binDir)
			output, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("expected placeholder credentials to fail, got output %q", output)
			}
			if !strings.Contains(string(output), "placeholder") {
				t.Fatalf("expected placeholder error message, got %q", output)
			}
		})
	}
}

func TestLocalRunnerForwardsSubcommandAndSkipsVite(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	envFile := "ENABLE_LIVE_DEV_SERVER=true\nENABLE_EMBEDDED_DASHBOARD=true\nHOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nLOG_LEVEL=info\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n"
	writeEnvFile(t, filepath.Join(projectDir, ".env"), envFile)

	npmLog := filepath.Join(projectDir, "npm.log")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"), "admin", "reset")
	cmd.Env = cleanRunnerEnv(binDir, "FAKE_NPM_LOG="+npmLog)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run local script: %v\n%s", err, output)
	}
	if !strings.HasSuffix(string(output), "|admin reset") {
		t.Fatalf("expected forwarded args 'admin reset', got %q", output)
	}
	if _, statErr := os.Stat(npmLog); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("npm should not be invoked for CLI subcommands")
	}
}

func TestLocalRunnerHelpAndCustomEnvFile(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	helpCmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"), "--help")
	helpCmd.Env = cleanRunnerEnv(binDir)
	helpOut, err := helpCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--help failed: %v\n%s", err, helpOut)
	}
	if !strings.Contains(string(helpOut), "--env-file") || !strings.Contains(string(helpOut), "--build-web") {
		t.Fatalf("unexpected --help output: %q", helpOut)
	}

	callerDir := t.TempDir()
	writeEnvFile(t, filepath.Join(callerDir, "custom.env"), "HOST=127.0.0.1\nPORT=7070\nDATA_DIR=./.local/data\nENABLE_EMBEDDED_DASHBOARD=true\nLOG_LEVEL=warn\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")

	envCmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"), "--env-file", "custom.env")
	envCmd.Dir = callerDir
	envCmd.Env = cleanRunnerEnv(binDir)
	output, err := envCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--env-file failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "|7070|./.local/data|warn|") {
		t.Fatalf("custom env file values not loaded: %q", output)
	}
}

func TestLocalRunnerBuildWeb(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_EMBEDDED_DASHBOARD=true\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")

	if err := os.Remove(filepath.Join(projectDir, "internal", "server", "web", "dist", "index.html")); err != nil {
		t.Fatal(err)
	}
	npmLog := filepath.Join(projectDir, "npm.log")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"), "--build-web")
	cmd.Env = cleanRunnerEnv(binDir, "FAKE_NPM_LOG="+npmLog, "FAKE_NPM_BUILD_CREATE_DIST=1")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--build-web failed: %v\n%s", err, output)
	}
	logged, err := os.ReadFile(npmLog)
	if err != nil || !strings.Contains(string(logged), "--prefix web run build") {
		t.Fatalf("expected npm build invocation, got %q (err=%v)", logged, err)
	}

	if err := os.RemoveAll(filepath.Join(projectDir, "web", "node_modules")); err != nil {
		t.Fatal(err)
	}
	failCmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"), "--build-web")
	failCmd.Env = cleanRunnerEnv(binDir)
	failOut, err := failCmd.CombinedOutput()
	if err == nil || !strings.Contains(string(failOut), "node_modules") {
		t.Fatalf("expected missing node_modules error, got err=%v output=%q", err, failOut)
	}
}

func TestLocalRunnerChecksEmbeddedDist(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	if err := os.Remove(filepath.Join(projectDir, "internal", "server", "web", "dist", "index.html")); err != nil {
		t.Fatal(err)
	}

	writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_EMBEDDED_DASHBOARD=true\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	failCmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
	failCmd.Env = cleanRunnerEnv(binDir)
	failOut, err := failCmd.CombinedOutput()
	if err == nil || !strings.Contains(string(failOut), "dist") {
		t.Fatalf("expected missing dist error, got err=%v output=%q", err, failOut)
	}

	writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_EMBEDDED_DASHBOARD=false\nEXTERNAL_DASHBOARD_URL=http://127.0.0.1:5173\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")
	okCmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
	okCmd.Env = cleanRunnerEnv(binDir)
	if out, err := okCmd.CombinedOutput(); err != nil {
		t.Fatalf("expected external dashboard mode to skip dist check, got err=%v output=%q", err, out)
	}
}

func TestLocalRunnerLiveDevSupervision(t *testing.T) {
	t.Run("SIGTERM stops both Go and Vite cleanly", func(t *testing.T) {
		projectDir, binDir := setupLocalRunner(t)
		writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_LIVE_DEV_SERVER=true\nLIVE_DEV_SERVER_PORT=5173\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")

		goStart := filepath.Join(projectDir, "go.started")
		goStop := filepath.Join(projectDir, "go.stopped")
		npmStart := filepath.Join(projectDir, "npm.started")
		npmStop := filepath.Join(projectDir, "npm.stopped")

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
		cmd.Env = cleanRunnerEnv(
			binDir,
			"FAKE_GO_MODE=sleep",
			"FAKE_GO_START_FILE="+goStart,
			"FAKE_GO_STOP_FILE="+goStop,
			"FAKE_NPM_START_FILE="+npmStart,
			"FAKE_NPM_STOP_FILE="+npmStop,
		)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}

		waitForFile(t, goStart, 5*time.Second)
		waitForFile(t, npmStart, 5*time.Second)

		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()
		waitForFile(t, goStop, 5*time.Second)
		waitForFile(t, npmStop, 5*time.Second)
	})

	t.Run("Vite early exit stops Go and exits non-zero", func(t *testing.T) {
		projectDir, binDir := setupLocalRunner(t)
		writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_LIVE_DEV_SERVER=true\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")

		goStart := filepath.Join(projectDir, "go.started")
		goStop := filepath.Join(projectDir, "go.stopped")

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
		cmd.Env = cleanRunnerEnv(
			binDir,
			"FAKE_GO_MODE=sleep",
			"FAKE_GO_START_FILE="+goStart,
			"FAKE_GO_STOP_FILE="+goStop,
			"FAKE_NPM_MODE=fail",
		)
		output, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 17 {
			t.Fatalf("expected exit code 17, got err=%v output=%q", err, output)
		}
		waitForFile(t, goStop, 5*time.Second)
	})

	t.Run("Go early exit stops Vite and exits non-zero", func(t *testing.T) {
		projectDir, binDir := setupLocalRunner(t)
		writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_LIVE_DEV_SERVER=true\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")

		npmStart := filepath.Join(projectDir, "npm.started")
		npmStop := filepath.Join(projectDir, "npm.stopped")

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
		cmd.Env = cleanRunnerEnv(
			binDir,
			"FAKE_GO_MODE=fail",
			"FAKE_NPM_START_FILE="+npmStart,
			"FAKE_NPM_STOP_FILE="+npmStop,
		)
		output, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 42 {
			t.Fatalf("expected exit code 42, got err=%v output=%q", err, output)
		}
		waitForFile(t, npmStop, 5*time.Second)
	})
}

func TestLocalRunnerNoViteFlag(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_LIVE_DEV_SERVER=true\nENABLE_EMBEDDED_DASHBOARD=true\nLOG_LEVEL=info\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")

	npmLog := filepath.Join(projectDir, "npm.log")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"), "--no-vite")
	cmd.Env = cleanRunnerEnv(binDir, "FAKE_NPM_LOG="+npmLog)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("--no-vite failed: %v\n%s", err, output)
	}
	if _, statErr := os.Stat(npmLog); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("npm should not be invoked when --no-vite is passed")
	}
}

func TestLocalRunnerInjectsVersionFromManifest(t *testing.T) {
	projectDir, binDir := setupLocalRunner(t)
	writeEnvFile(t, filepath.Join(projectDir, ".env"), "HOST=127.0.0.1\nPORT=8080\nDATA_DIR=./.local/data\nENABLE_LIVE_DEV_SERVER=false\nENABLE_EMBEDDED_DASHBOARD=true\nLOG_LEVEL=info\nADMIN_PASSWORD=test-pass\nSECRET_KEY=0123456789abcdef0123456789abcdef\n")
	if err := os.WriteFile(filepath.Join(projectDir, "VERSION"), []byte("1.2.3+build9\n"), 0600); err != nil {
		t.Fatal(err)
	}

	buildLog := filepath.Join(projectDir, "go-build.log")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(projectDir, "scripts", "run-local.sh"))
	cmd.Env = cleanRunnerEnv(binDir, "FAKE_GO_BUILD_LOG="+buildLog)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run-local.sh failed: %v\n%s", err, output)
	}
	logged, err := os.ReadFile(buildLog)
	if err != nil {
		t.Fatal(err)
	}
	want := "-X github.com/micazi/tickify-os/internal/core/config.AppVersion=1.2.3+build9"
	if !strings.Contains(string(logged), want) {
		t.Fatalf("ldflags = %q, want %q", string(logged), want)
	}
}
