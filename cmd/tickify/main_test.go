package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func buildServerBinary(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "tickify")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v\n%s", err, output)
	}
	return binary
}

func runServerExpectingExit(t *testing.T, binary string, env []string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary)
	cmd.Env = env
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("server did not exit within 3 seconds: %v\n%s", ctx.Err(), output)
	}
	return output, err
}

func availablePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve test port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatalf("release test port: %v", err)
	}
	return port
}

func serverEnvironment(dataDir string, port int) []string {
	return []string{
		"HOST=127.0.0.1",
		"PORT=" + strconv.Itoa(port),
		"DATA_DIR=" + dataDir,
		"ADMIN_USER=admin",
		"ADMIN_PASSWORD=test-password",
		"SECRET_KEY=test-secret-key-with-at-least-32-bytes",
	}
}

func TestServerEndToEnd(t *testing.T) {
	binary := buildServerBinary(t)
	dataDir := filepath.Join(t.TempDir(), "nested", "data")
	client := &http.Client{Timeout: 500 * time.Millisecond}
	var cmd *exec.Cmd
	var processDone chan error
	var baseURL string
	var response *http.Response
	for attempt := 0; attempt < 3 && response == nil; attempt++ {
		port := availablePort(t)
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
		cmd = exec.Command(binary)
		cmd.Env = serverEnvironment(dataDir, port)
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		if err := cmd.Start(); err != nil {
			t.Fatalf("start server: %v", err)
		}
		processDone = make(chan error, 1)
		currentCmd, currentDone := cmd, processDone
		go func() { currentDone <- currentCmd.Wait() }()

		retry := false
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var err error
			response, err = client.Get(baseURL + "/healthz")
			if err == nil {
				break
			}
			select {
			case err := <-processDone:
				if strings.Contains(output.String(), "address already in use") && attempt < 2 {
					retry = true
					break
				}
				t.Fatalf("server exited before becoming healthy: %v\n%s", err, output.String())
			default:
			}
			if retry {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if retry {
			continue
		}
		if response == nil {
			_ = cmd.Process.Kill()
			<-processDone
			t.Fatalf("server did not become healthy within 5 seconds\n%s", output.String())
		}
		break
	}
	if response == nil {
		t.Fatal("server could not acquire a free test port after 3 attempts")
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			<-processDone
		}
	})
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", response.StatusCode)
	}
	if got := response.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	var body map[string]string
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("health status = %q, want ok", body["status"])
	}

	missing, err := client.Get(baseURL + "/missing")
	if err != nil {
		t.Fatalf("GET /missing: %v", err)
	}
	missing.Body.Close()
	if missing.StatusCode != http.StatusNotFound {
		t.Errorf("GET /missing status = %d, want 404", missing.StatusCode)
	}

	wrongMethod, err := client.Post(baseURL+"/healthz", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST /healthz: %v", err)
	}
	wrongMethod.Body.Close()
	if wrongMethod.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /healthz status = %d, want 405", wrongMethod.StatusCode)
	}

	loginResponse, err := client.Post(baseURL+"/api/v1/session", "application/json", strings.NewReader(`{"username":"admin","password":"test-password"}`))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	loginResponse.Body.Close()
	if loginResponse.StatusCode != http.StatusOK || len(loginResponse.Cookies()) == 0 {
		t.Fatalf("login status=%d cookies=%d", loginResponse.StatusCode, len(loginResponse.Cookies()))
	}
	cookie := loginResponse.Cookies()[0]
	createRequest, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/tickers", strings.NewReader(`{"name":"Process test"}`))
	if err != nil {
		t.Fatal(err)
	}
	createRequest.Header.Set("Content-Type", "application/json")
	createRequest.AddCookie(cookie)
	createdTicker, err := client.Do(createRequest)
	if err != nil {
		t.Fatalf("create Ticker: %v", err)
	}
	var tickerBody struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(createdTicker.Body).Decode(&tickerBody); err != nil {
		t.Fatal(err)
	}
	createdTicker.Body.Close()
	if createdTicker.StatusCode != http.StatusCreated || tickerBody.Key == "" {
		t.Fatalf("create Ticker status=%d key missing=%v", createdTicker.StatusCode, tickerBody.Key == "")
	}
	progressRequest, err := http.NewRequest(http.MethodPut, baseURL+"/api/v1/progress/process-job", strings.NewReader(`{"title":"Process job","progress_type":"percentage","percentage":25,"sequence":1}`))
	if err != nil {
		t.Fatal(err)
	}
	progressRequest.Header.Set("Content-Type", "application/json")
	progressRequest.Header.Set("Authorization", "Bearer "+tickerBody.Key)
	progressResponse, err := client.Do(progressRequest)
	if err != nil {
		t.Fatalf("start progress: %v", err)
	}
	progressResponse.Body.Close()
	if progressResponse.StatusCode != http.StatusCreated {
		t.Fatalf("start progress status=%d", progressResponse.StatusCode)
	}
	feedRequest, err := http.NewRequest(http.MethodGet, baseURL+"/api/v1/feed", nil)
	if err != nil {
		t.Fatal(err)
	}
	feedRequest.AddCookie(cookie)
	feedResponse, err := client.Do(feedRequest)
	if err != nil {
		t.Fatalf("load feed: %v", err)
	}
	var feedBody struct {
		Active []struct {
			Progress struct {
				ExternalID string  `json:"external_id"`
				Percentage float64 `json:"percentage"`
			} `json:"progress"`
		} `json:"active"`
	}
	if err := json.NewDecoder(feedResponse.Body).Decode(&feedBody); err != nil {
		t.Fatal(err)
	}
	feedResponse.Body.Close()
	if feedResponse.StatusCode != http.StatusOK || len(feedBody.Active) != 1 || feedBody.Active[0].Progress.ExternalID != "process-job" || feedBody.Active[0].Progress.Percentage != 25 {
		t.Fatalf("process feed status=%d active=%+v", feedResponse.StatusCode, feedBody.Active)
	}

	if info, err := os.Stat(dataDir); err != nil || !info.IsDir() {
		t.Errorf("data directory was not created: info=%v err=%v", info, err)
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("interrupt server: %v", err)
	}
	select {
	case err := <-processDone:
		if err != nil {
			t.Fatalf("server did not exit cleanly: %v", err)
		}
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-processDone
		t.Fatal("server did not exit within 3 seconds after interrupt")
	}
}

func TestServerStartupRegressions(t *testing.T) {
	binary := buildServerBinary(t)
	tests := []struct {
		name    string
		env     []string
		wantErr string
	}{
		{"missing port", []string{"HOST=127.0.0.1", "DATA_DIR=/tmp", "ADMIN_USER=admin", "ADMIN_PASSWORD=test-password", "SECRET_KEY=test-secret-key-with-at-least-32-bytes"}, "PORT is required"},
		{"missing external dashboard URL", append(serverEnvironment(t.TempDir(), 8080), "ENABLE_EMBEDDED_DASHBOARD=false"), "EXTERNAL_DASHBOARD_URL is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := runServerExpectingExit(t, binary, tt.env)
			if err == nil || !strings.Contains(string(output), tt.wantErr) {
				t.Fatalf("startup error = %v, output = %q, want %q", err, output, tt.wantErr)
			}
		})
	}

	t.Run("unwritable data path", func(t *testing.T) {
		filePath := filepath.Join(t.TempDir(), "not-a-directory")
		if err := os.WriteFile(filePath, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		output, err := runServerExpectingExit(t, binary, serverEnvironment(filePath, 8080))
		if err == nil || !strings.Contains(string(output), "create data directory") {
			t.Fatalf("startup error = %v, output = %q, want data directory error", err, output)
		}
	})

	t.Run("occupied port", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		port := listener.Addr().(*net.TCPAddr).Port
		output, err := runServerExpectingExit(t, binary, serverEnvironment(filepath.Join(t.TempDir(), "data"), port))
		if err == nil || !strings.Contains(string(output), "address already in use") {
			t.Fatalf("startup error = %v, output = %q, want occupied port error", err, output)
		}
		if strings.Contains(string(output), "server listening") {
			t.Fatalf("server claimed to be listening before bind succeeded: %q", output)
		}
	})

	t.Run("invalid log level", func(t *testing.T) {
		env := append(serverEnvironment(filepath.Join(t.TempDir(), "data"), 8080), "LOG_LEVEL=bogus")
		output, err := runServerExpectingExit(t, binary, env)
		if err == nil || !strings.Contains(string(output), "LOG_LEVEL") {
			t.Fatalf("startup error = %v, output = %q, want LOG_LEVEL error", err, output)
		}
	})
}

func TestServerStructuredLoggingAndAdminReset(t *testing.T) {
	binary := buildServerBinary(t)
	dataDir := t.TempDir()
	port := availablePort(t)

	// 1. Start server first so admin account is bootstrapped, then interrupt to verify JSON logs.
	srvCmd := exec.Command(binary)
	srvCmd.Env = serverEnvironment(dataDir, port)
	var srvOut bytes.Buffer
	srvCmd.Stdout = &srvOut
	srvCmd.Stderr = &srvOut
	if err := srvCmd.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srvCmd.Wait() }()

	client := &http.Client{Timeout: 500 * time.Millisecond}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(5 * time.Second)
	healthy := false
	for time.Now().Before(deadline) {
		resp, err := client.Get(baseURL + "/healthz")
		if err == nil {
			resp.Body.Close()
			healthy = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !healthy {
		_ = srvCmd.Process.Kill()
		<-done
		t.Fatalf("server did not become healthy:\n%s", srvOut.String())
	}
	_ = srvCmd.Process.Signal(os.Interrupt)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server exit error: %v\n%s", err, srvOut.String())
		}
	case <-time.After(3 * time.Second):
		_ = srvCmd.Process.Kill()
		<-done
		t.Fatal("server did not exit after interrupt")
	}

	raw := srvOut.String()
	for _, secret := range []string{"test-password", "test-secret-key-with-at-least-32-bytes"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("server JSON logs leaked secret %q:\n%s", secret, raw)
		}
	}
	var sawLifecycle bool
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("invalid JSON log line: %v\n%s", err, line)
		}
		if rec["category"] == "lifecycle" {
			sawLifecycle = true
		}
	}
	if !sawLifecycle {
		t.Fatalf("expected lifecycle JSON log lines, got:\n%s", raw)
	}

	// 2. Run admin reset on the initialized database with LOG_FORMAT=text.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resetCmd := exec.CommandContext(ctx, binary, "admin", "reset")
	resetCmd.Env = append(serverEnvironment(dataDir, port), "LOG_FORMAT=text")
	resetOut, err := resetCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("admin reset failed: %v\n%s", err, resetOut)
	}
	if !strings.Contains(string(resetOut), "category=lifecycle") || !strings.Contains(string(resetOut), "category=security") {
		t.Fatalf("expected structured text logs from admin reset, got:\n%s", resetOut)
	}
	for _, secret := range []string{"test-password", "test-secret-key-with-at-least-32-bytes"} {
		if strings.Contains(string(resetOut), secret) {
			t.Fatalf("admin reset output leaked secret %q:\n%s", secret, resetOut)
		}
	}
}
