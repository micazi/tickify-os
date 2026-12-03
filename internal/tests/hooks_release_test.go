package tests_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "master")
	runGit(t, dir, "config", "user.name", "Tickify Test")
	runGit(t, dir, "config", "user.email", "test@tickify.dev")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func copyRepoFile(t *testing.T, srcRel, dstDir, dstRel string, mode os.FileMode) string {
	t.Helper()
	src := filepath.Join(moduleRoot(t), srcRel)
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", srcRel, err)
	}
	dst := filepath.Join(dstDir, dstRel)
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
	return dst
}

func writeTestFile(t *testing.T, dir, rel, content string, mode os.FileMode) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func runScript(t *testing.T, dir, scriptPath string, extraEnv []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(scriptPath, args...)
	cmd.Dir = dir
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

func pathWithDir(binDir string) []string {
	return []string{"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH")}
}

func copyAllHooksAndInstaller(t *testing.T, dir string) {
	t.Helper()
	copyRepoFile(t, "scripts/install-hooks.sh", dir, "scripts/install-hooks.sh", 0755)
	for _, hook := range []string{"pre-commit", "commit-msg", "post-commit", "pre-push"} {
		copyRepoFile(t, filepath.Join(".githooks", hook), dir, filepath.Join(".githooks", hook), 0755)
	}
}

func TestInstallHooksScript(t *testing.T) {
	repo := initTempGitRepo(t)
	copyAllHooksAndInstaller(t, repo)
	installer := filepath.Join(repo, "scripts", "install-hooks.sh")

	out, err := runScript(t, repo, installer, nil, "--help")
	if err != nil {
		t.Fatalf("--help failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Usage:") || !strings.Contains(out, "--uninstall") {
		t.Fatalf("unexpected --help output:\n%s", out)
	}

	out, err = runScript(t, repo, installer, nil)
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, out)
	}
	got := runGit(t, repo, "config", "--get", "core.hooksPath")
	if got != ".githooks" {
		t.Fatalf("core.hooksPath = %q, want %q", got, ".githooks")
	}
	for _, hook := range []string{"pre-commit", "commit-msg", "post-commit", "pre-push"} {
		info, statErr := os.Stat(filepath.Join(repo, ".githooks", hook))
		if statErr != nil {
			t.Fatalf("stat %s: %v", hook, statErr)
		}
		if info.Mode()&0111 == 0 {
			t.Fatalf("hook %s is not executable: %v", hook, info.Mode())
		}
	}

	out, err = runScript(t, repo, installer, nil, "--uninstall")
	if err != nil {
		t.Fatalf("--uninstall failed: %v\n%s", err, out)
	}
	cmd := exec.Command("git", "config", "--get", "core.hooksPath")
	cmd.Dir = repo
	if err := cmd.Run(); err == nil {
		t.Fatalf("expected core.hooksPath to be unset after --uninstall")
	}

	// Idempotent second uninstall.
	if out, err = runScript(t, repo, installer, nil, "--uninstall"); err != nil {
		t.Fatalf("second --uninstall failed: %v\n%s", err, out)
	}
}

func TestPreCommitHook(t *testing.T) {
	t.Run("formatted and unformatted Go blobs", func(t *testing.T) {
		repo := initTempGitRepo(t)
		hook := copyRepoFile(t, ".githooks/pre-commit", repo, ".githooks/pre-commit", 0755)

		writeTestFile(t, repo, "main.go", "package main\n\nfunc main() {}\n", 0644)
		runGit(t, repo, "add", "main.go")
		if out, err := runScript(t, repo, hook, nil); err != nil {
			t.Fatalf("expected formatted go file to pass: %v\n%s", err, out)
		}

		// Stage unformatted Go blob, then format working tree file to verify staged blob check.
		writeTestFile(t, repo, "main.go", "package main\nfunc   main( ){\n}\n", 0644)
		runGit(t, repo, "add", "main.go")
		writeTestFile(t, repo, "main.go", "package main\n\nfunc main() {}\n", 0644)
		if out, err := runScript(t, repo, hook, nil); err == nil {
			t.Fatalf("expected unformatted staged go blob to fail, output:\n%s", out)
		}
	})

	t.Run("forbidden and allowed paths", func(t *testing.T) {
		forbidden := []string{
			".env",
			"secret.env",
			".env.local",
			"tickify.db",
			"tickify.db-wal",
			"tickify.db-shm",
			".local/dev.sh",
		}
		for _, path := range forbidden {
			repo := initTempGitRepo(t)
			hook := copyRepoFile(t, ".githooks/pre-commit", repo, ".githooks/pre-commit", 0755)
			writeTestFile(t, repo, path, "secret\n", 0644)
			runGit(t, repo, "add", "-f", path)
			if out, err := runScript(t, repo, hook, nil); err == nil {
				t.Fatalf("expected forbidden path %s to be blocked, output:\n%s", path, out)
			}
		}

		repo := initTempGitRepo(t)
		hook := copyRepoFile(t, ".githooks/pre-commit", repo, ".githooks/pre-commit", 0755)
		writeTestFile(t, repo, ".env.example", "PORT=8080\n", 0644)
		runGit(t, repo, "add", ".env.example")
		if out, err := runScript(t, repo, hook, nil); err != nil {
			t.Fatalf("expected .env.example to be allowed: %v\n%s", err, out)
		}
	})

	t.Run("VERSION validation", func(t *testing.T) {
		for _, bad := range []string{"v1.0.0", "1.0", "1.0.0+", "1.0.0-", "not-semver"} {
			repo := initTempGitRepo(t)
			hook := copyRepoFile(t, ".githooks/pre-commit", repo, ".githooks/pre-commit", 0755)
			writeTestFile(t, repo, "VERSION", bad+"\n", 0644)
			runGit(t, repo, "add", "VERSION")
			if out, err := runScript(t, repo, hook, nil); err == nil {
				t.Fatalf("expected invalid VERSION %q to fail, output:\n%s", bad, out)
			}
		}
		for _, good := range []string{"1.0.0-rc+26120212", "1.0.0", "1.2.3-beta.1+build.9"} {
			repo := initTempGitRepo(t)
			hook := copyRepoFile(t, ".githooks/pre-commit", repo, ".githooks/pre-commit", 0755)
			writeTestFile(t, repo, "VERSION", good, 0644)
			runGit(t, repo, "add", "VERSION")
			if out, err := runScript(t, repo, hook, nil); err != nil {
				t.Fatalf("expected valid VERSION %q to pass: %v\n%s", good, err, out)
			}
		}
	})

	t.Run("web TypeScript and dist parity", func(t *testing.T) {
		repo := initTempGitRepo(t)
		hook := copyRepoFile(t, ".githooks/pre-commit", repo, ".githooks/pre-commit", 0755)
		writeTestFile(t, repo, "web/tsconfig.json", "{}\n", 0644)
		writeTestFile(t, repo, "web/src/app.ts", "export const ok = 1;\n", 0644)
		writeTestFile(t, repo, "web/node_modules/.bin/tsc", "#!/bin/sh\nexit 0\n", 0755)
		runGit(t, repo, "add", "web/src/app.ts")

		// Missing dist/ changes must block.
		if out, err := runScript(t, repo, hook, nil); err == nil {
			t.Fatalf("expected missing internal/server/web/dist/ changes to fail, output:\n%s", out)
		}

		// Failing tsc must block even when dist/ is staged.
		writeTestFile(t, repo, "internal/server/web/dist/index.html", "<html></html>\n", 0644)
		runGit(t, repo, "add", "internal/server/web/dist/index.html")
		writeTestFile(t, repo, "web/node_modules/.bin/tsc", "#!/bin/sh\necho 'TS error' >&2\nexit 1\n", 0755)
		if out, err := runScript(t, repo, hook, nil); err == nil {
			t.Fatalf("expected failing tsc to block commit, output:\n%s", out)
		}

		// Missing tsc binary must block.
		if err := os.Remove(filepath.Join(repo, "web/node_modules/.bin/tsc")); err != nil {
			t.Fatal(err)
		}
		if out, err := runScript(t, repo, hook, nil); err == nil {
			t.Fatalf("expected missing tsc binary to block commit, output:\n%s", out)
		}

		// Passing tsc + staged dist/ passes.
		writeTestFile(t, repo, "web/node_modules/.bin/tsc", "#!/bin/sh\nexit 0\n", 0755)
		if out, err := runScript(t, repo, hook, nil); err != nil {
			t.Fatalf("expected valid web commit with dist/ and passing tsc to succeed: %v\n%s", err, out)
		}
	})
}

func TestCommitMsgHook(t *testing.T) {
	repo := initTempGitRepo(t)
	hook := copyRepoFile(t, ".githooks/commit-msg", repo, ".githooks/commit-msg", 0755)

	valid := []string{
		"feat(api): add filter\n",
		"fix!: breaking change\n",
		"chore: bump version\n",
		"Merge branch 'main'\n",
		"Revert \"feat: x\"\n",
		"fixup! feat: x\n",
		"squash! fix: y\n",
	}
	for _, msg := range valid {
		msgFile := writeTestFile(t, repo, "COMMIT_EDITMSG", msg, 0644)
		if out, err := runScript(t, repo, hook, nil, msgFile); err != nil {
			t.Fatalf("expected commit message %q to pass: %v\n%s", strings.TrimSpace(msg), err, out)
		}
	}

	invalid := []string{
		"bad message\n",
		"FEAT: uppercase\n",
		"feat(Bad_Scope): x\n",
		"feat: \n",
		"release: v1.0.0\n",
		"release: 1.0\n",
		"release: \n",
		"\n",
	}
	for _, msg := range invalid {
		msgFile := writeTestFile(t, repo, "COMMIT_EDITMSG", msg, 0644)
		if out, err := runScript(t, repo, hook, nil, msgFile); err == nil {
			t.Fatalf("expected commit message %q to be rejected, output:\n%s", strings.TrimSpace(msg), out)
		}
	}
}

func TestCommitMsgReleaseChangelog(t *testing.T) {
	repo := initTempGitRepo(t)
	copyRepoFile(t, ".githooks/commit-msg", repo, ".githooks/commit-msg", 0755)
	copyRepoFile(t, ".githooks/post-commit", repo, ".githooks/post-commit", 0755)
	runGit(t, repo, "config", "core.hooksPath", ".githooks")

	// Reject when VERSION is missing or unstaged.
	writeTestFile(t, repo, "VERSION", "0.8.0\n", 0644)
	cmd := exec.Command("git", "commit", "--allow-empty", "-m", "release: 0.8.0")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected release commit without staged VERSION to fail, output:\n%s", out)
	}

	// Reject when release version mismatches staged VERSION.
	runGit(t, repo, "add", "VERSION")
	cmd = exec.Command("git", "commit", "-m", "release: 1.0.0")
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected mismatched release version to fail, output:\n%s", out)
	}

	// Create mixed commits before first release.
	writeTestFile(t, repo, "a.txt", "1\n", 0644)
	runGit(t, repo, "add", "a.txt")
	runGit(t, repo, "commit", "-m", "feat(api): add notify endpoint")

	writeTestFile(t, repo, "b.txt", "2\n", 0644)
	runGit(t, repo, "add", "b.txt")
	runGit(t, repo, "commit", "-m", "ci: add workflow")

	writeTestFile(t, repo, "c.txt", "3\n", 0644)
	runGit(t, repo, "add", "c.txt")
	runGit(t, repo, "commit", "-m", "fix(feed)!: handle empty page")

	writeTestFile(t, repo, "d.txt", "4\n", 0644)
	runGit(t, repo, "add", "d.txt")
	runGit(t, repo, "commit", "-m", "chore: tidy scripts")

	// Stage VERSION and commit release 0.9.0 with optional message.
	writeTestFile(t, repo, "VERSION", "0.9.0+26120101\n", 0644)
	runGit(t, repo, "add", "VERSION")
	runGit(t, repo, "commit", "-m", "release: 0.9.0: First beta")

	if st := runGit(t, repo, "status", "--porcelain", "--", "CHANGELOG.md"); st != "" {
		t.Fatalf("expected clean CHANGELOG.md after 0.9.0 release commit, got: %q", st)
	}
	changelog := runGit(t, repo, "show", "HEAD:CHANGELOG.md")
	for _, want := range []string{
		"## 0.9.0: First beta",
		"- **CHORE**: tidy scripts",
		"- **FIX(FEED)!**: handle empty page",
		"- **FEAT(API)**: add notify endpoint",
	} {
		if !strings.Contains(changelog, want) {
			t.Fatalf("expected %q in CHANGELOG.md, got:\n%s", want, changelog)
		}
	}
	if strings.Contains(changelog, "add workflow") {
		t.Fatalf("did not expect ci commit in CHANGELOG.md, got:\n%s", changelog)
	}

	// Add commits for 1.0.0 and verify only commits after 0.9.0 are prepended.
	writeTestFile(t, repo, "e.txt", "5\n", 0644)
	runGit(t, repo, "add", "e.txt")
	runGit(t, repo, "commit", "-m", "perf(sqlite): batch inserts")

	writeTestFile(t, repo, "f.txt", "6\n", 0644)
	runGit(t, repo, "add", "f.txt")
	runGit(t, repo, "commit", "-m", "build: tweak dockerfile")

	writeTestFile(t, repo, "g.txt", "7\n", 0644)
	runGit(t, repo, "add", "g.txt")
	runGit(t, repo, "commit", "-m", "docs(readme): update quickstart")

	writeTestFile(t, repo, "VERSION", "1.0.0\n", 0644)
	runGit(t, repo, "add", "VERSION")
	runGit(t, repo, "commit", "-m", "release: 1.0.0")

	if st := runGit(t, repo, "status", "--porcelain", "--", "CHANGELOG.md"); st != "" {
		t.Fatalf("expected clean CHANGELOG.md after 1.0.0 release commit, got: %q", st)
	}
	changelog = runGit(t, repo, "show", "HEAD:CHANGELOG.md")
	idx100 := strings.Index(changelog, "## 1.0.0\n")
	idx090 := strings.Index(changelog, "## 0.9.0: First beta\n")
	if idx100 < 0 || idx090 < 0 || idx100 >= idx090 {
		t.Fatalf("expected ## 1.0.0 before ## 0.9.0: First beta, got:\n%s", changelog)
	}
	section100 := changelog[idx100:idx090]
	for _, want := range []string{
		"- **DOCS(README)**: update quickstart",
		"- **PERF(SQLITE)**: batch inserts",
	} {
		if !strings.Contains(section100, want) {
			t.Fatalf("expected %q in 1.0.0 section, got:\n%s", want, section100)
		}
	}
	if strings.Contains(section100, "tweak dockerfile") || strings.Contains(section100, "tidy scripts") {
		t.Fatalf("unexpected commit in 1.0.0 section:\n%s", section100)
	}

	// Re-committing / amending release: 1.0.0 must not duplicate the heading.
	runGit(t, repo, "commit", "--amend", "-m", "release: 1.0.0")
	changelogAfterAmend := runGit(t, repo, "show", "HEAD:CHANGELOG.md")
	if strings.Count(changelogAfterAmend, "## 1.0.0") != 1 {
		t.Fatalf("expected single ## 1.0.0 heading after amend, got:\n%s", changelogAfterAmend)
	}
}

func TestPrePushHook(t *testing.T) {
	repo := initTempGitRepo(t)
	hook := copyRepoFile(t, ".githooks/pre-push", repo, ".githooks/pre-push", 0755)
	writeTestFile(t, repo, "README.md", "hello\n", 0644)
	runGit(t, repo, "add", ".githooks/pre-push", "README.md")
	runGit(t, repo, "commit", "-m", "chore: initial commit")

	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "calls.log")
	writeTestFile(t, binDir, "go", "#!/bin/sh\nprintf 'go %s\\n' \"$*\" >> \""+logFile+"\"\nexit 0\n", 0755)
	writeTestFile(t, binDir, "npm", "#!/bin/sh\nprintf 'npm %s\\n' \"$*\" >> \""+logFile+"\"\nexit 0\n", 0755)

	out, err := runScript(t, repo, hook, pathWithDir(binDir))
	if err != nil {
		t.Fatalf("pre-push failed: %v\n%s", err, out)
	}
	callsBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := string(callsBytes)
	for _, want := range []string{"go vet ./...", "go test ./...", "npm --prefix web test"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("expected %q in pre-push calls, got:\n%s", want, calls)
		}
	}
	if tags := runGit(t, repo, "tag", "-l"); tags != "" {
		t.Fatalf("pre-push must not create tags, found: %q", tags)
	}
	if status := runGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("pre-push must not dirty working tree, found: %q", status)
	}

	// Failure propagation.
	writeTestFile(t, binDir, "npm", "#!/bin/sh\nexit 1\n", 0755)
	if _, err := runScript(t, repo, hook, pathWithDir(binDir)); err == nil {
		t.Fatalf("expected pre-push to fail when npm test fails")
	}
}

func TestReleaseImageScript(t *testing.T) {
	relScript := filepath.Join(".local", "scripts", "release-image.sh")
	if _, err := os.Stat(filepath.Join(moduleRoot(t), relScript)); os.IsNotExist(err) {
		t.Skip("local-only .local/scripts/release-image.sh not present in this checkout")
	}

	setupReleaseRepo := func(t *testing.T, version string) (string, string, string) {
		t.Helper()
		repo := initTempGitRepo(t)
		script := copyRepoFile(t, relScript, repo, relScript, 0755)
		writeTestFile(t, repo, ".gitignore", ".local/\n", 0644)
		writeTestFile(t, repo, "VERSION", version, 0644)
		runGit(t, repo, "add", ".gitignore", "VERSION")
		runGit(t, repo, "commit", "-m", "chore: initial release setup")

		binDir := t.TempDir()
		logFile := filepath.Join(t.TempDir(), "release.log")
		writeTestFile(t, binDir, "docker", "#!/bin/sh\nprintf 'docker %s\\n' \"$*\" >> \""+logFile+"\"\nexit 0\n", 0755)
		writeTestFile(t, binDir, "gh", "#!/bin/sh\nprintf 'gh %s\\n' \"$*\" >> \""+logFile+"\"\nexit 0\n", 0755)
		return repo, script, binDir + "|" + logFile
	}

	t.Run("--help", func(t *testing.T) {
		repo, script, binAndLog := setupReleaseRepo(t, "1.0.0-rc+26120212")
		binDir, _, _ := strings.Cut(binAndLog, "|")
		out, err := runScript(t, repo, script, pathWithDir(binDir), "--help")
		if err != nil {
			t.Fatalf("--help failed: %v\n%s", err, out)
		}
		if !strings.Contains(out, "Usage:") || !strings.Contains(out, "--latest") || !strings.Contains(out, "--publish") {
			t.Fatalf("unexpected --help output:\n%s", out)
		}
	})

	t.Run("preflight guards", func(t *testing.T) {
		repo, script, binAndLog := setupReleaseRepo(t, "1.0.0-rc+26120212")
		binDir, _, _ := strings.Cut(binAndLog, "|")

		// Missing tag.
		if out, err := runScript(t, repo, script, pathWithDir(binDir), "--no-fetch"); err == nil {
			t.Fatalf("expected missing tag to fail, output:\n%s", out)
		}

		// Tag pointing to non-HEAD commit.
		runGit(t, repo, "tag", "-a", "v1.0.0-rc", "-m", "old tag")
		writeTestFile(t, repo, "README.md", "next\n", 0644)
		runGit(t, repo, "add", "README.md")
		runGit(t, repo, "commit", "-m", "docs: add readme")
		if out, err := runScript(t, repo, script, pathWithDir(binDir), "--no-fetch"); err == nil {
			t.Fatalf("expected tag not on HEAD to fail, output:\n%s", out)
		}

		// Move tag to HEAD, then test dirty working tree.
		runGit(t, repo, "tag", "-f", "-a", "v1.0.0-rc", "-m", "head tag")
		writeTestFile(t, repo, "untracked.txt", "dirty\n", 0644)
		if out, err := runScript(t, repo, script, pathWithDir(binDir), "--no-fetch"); err == nil {
			t.Fatalf("expected dirty tree to fail, output:\n%s", out)
		}
		if err := os.Remove(filepath.Join(repo, "untracked.txt")); err != nil {
			t.Fatal(err)
		}

		// --latest blocked on prerelease without --force-latest.
		if out, err := runScript(t, repo, script, pathWithDir(binDir), "--no-fetch", "--latest", "--dry-run"); err == nil {
			t.Fatalf("expected --latest on prerelease to fail, output:\n%s", out)
		}

		// --dry-run succeeds on valid prerelease and does not invoke docker buildx build.
		out, err := runScript(t, repo, script, pathWithDir(binDir), "--no-fetch", "--dry-run")
		if err != nil {
			t.Fatalf("expected --dry-run to succeed: %v\n%s", err, out)
		}
		if !strings.Contains(out, "docker buildx build --platform linux/amd64,linux/arm64 -t ghcr.io/micazi/tickify-os:1.0.0-rc") || !strings.Contains(out, "--push .") {
			t.Fatalf("unexpected --dry-run output:\n%s", out)
		}
		_, logFile, _ := strings.Cut(binAndLog, "|")
		if logData, readErr := os.ReadFile(logFile); readErr == nil && strings.Contains(string(logData), "buildx build") {
			t.Fatalf("--dry-run must not execute docker buildx build, log:\n%s", string(logData))
		}

		// --force-latest allows --latest on prerelease in --dry-run.
		out, err = runScript(t, repo, script, pathWithDir(binDir), "--no-fetch", "--latest", "--force-latest", "--dry-run")
		if err != nil {
			t.Fatalf("expected --force-latest to succeed: %v\n%s", err, out)
		}
		if !strings.Contains(out, "-t ghcr.io/micazi/tickify-os:latest") {
			t.Fatalf("expected :latest tag in --dry-run output:\n%s", out)
		}
	})

	t.Run("stable release push and publish with shims", func(t *testing.T) {
		repo, script, binAndLog := setupReleaseRepo(t, "1.0.0+26120301\n")
		binDir, logFile, _ := strings.Cut(binAndLog, "|")
		runGit(t, repo, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
		headSHA := runGit(t, repo, "rev-parse", "HEAD")

		out, err := runScript(t, repo, script, pathWithDir(binDir), "--no-fetch", "--latest", "--publish")
		if err != nil {
			t.Fatalf("release-image.sh failed: %v\n%s", err, out)
		}
		logBytes, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatal(err)
		}
		logText := string(logBytes)
		expectedParts := []string{
			"docker buildx version",
			"docker buildx build --platform linux/amd64,linux/arm64",
			"-t ghcr.io/micazi/tickify-os:1.0.0",
			"-t ghcr.io/micazi/tickify-os:latest",
			"--label org.opencontainers.image.version=1.0.0",
			"--label org.opencontainers.image.revision=" + headSHA,
			"--label org.opencontainers.image.source=https://github.com/micazi/tickify-os",
			"--push .",
			"gh release edit v1.0.0 --draft=false",
		}
		for _, want := range expectedParts {
			if !strings.Contains(logText, want) {
				t.Fatalf("expected %q in shim log:\n%s", want, logText)
			}
		}
	})

	t.Run("fetches tags from default gh remote", func(t *testing.T) {
		repo, script, binAndLog := setupReleaseRepo(t, "1.0.0\n")
		binDir, _, _ := strings.Cut(binAndLog, "|")
		bare := filepath.Join(t.TempDir(), "remote.git")
		runGit(t, t.TempDir(), "init", "--bare", bare)
		runGit(t, repo, "remote", "add", "gh", bare)
		runGit(t, repo, "push", "gh", "master")
		runGit(t, repo, "tag", "-a", "v1.0.0", "-m", "v1.0.0")
		runGit(t, repo, "push", "gh", "v1.0.0")
		runGit(t, repo, "tag", "-d", "v1.0.0")

		out, err := runScript(t, repo, script, pathWithDir(binDir), "--dry-run")
		if err != nil {
			t.Fatalf("expected release-image.sh to fetch v1.0.0 from gh remote: %v\n%s", err, out)
		}
		if !strings.Contains(out, "ghcr.io/micazi/tickify-os:1.0.0") {
			t.Fatalf("unexpected output:\n%s", out)
		}
	})
}

func TestCIWorkflowDefinition(t *testing.T) {
	path := filepath.Join(moduleRoot(t), ".github", "workflows", "ci.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	yml := string(data)

	requiredSnippets := []string{
		"branches: [master]",
		"workflow_dispatch:",
		"contents: read",
		"contents: write",
		"go-version-file: go.mod",
		"gofmt -l .",
		"go vet ./...",
		"go test -race -count=1 ./...",
		"npm --prefix web ci",
		"npm --prefix web test",
		"npm --prefix web run build",
		"git diff --exit-code -- internal/server/web/dist",
		"git status --porcelain -- internal/server/web/dist",
		"needs: [go, web]",
		"github.event_name == 'push' && github.ref == 'refs/heads/master'",
		"git ls-remote --tags origin",
		"gh release create",
		"--draft",
		"--verify-tag",
		"--prerelease",
	}
	for _, want := range requiredSnippets {
		if !strings.Contains(yml, want) {
			t.Errorf(".github/workflows/ci.yml missing required snippet %q", want)
		}
	}
	if strings.Contains(yml, "docker buildx build") || strings.Contains(yml, "docker/build-push-action") {
		t.Errorf(".github/workflows/ci.yml must not build or push Docker images")
	}
}
