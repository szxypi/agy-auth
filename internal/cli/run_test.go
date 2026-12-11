package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fikrilal/agy-auth/internal/agy"
)

func newRunTestEnv(t *testing.T, withGeminiTree bool) (*testEnv, string) {
	t.Helper()
	dir := t.TempDir()
	var tokenPath string
	var geminiDir string
	if withGeminiTree {
		geminiDir = filepath.Join(dir, ".gemini")
		tokenPath = filepath.Join(geminiDir, "antigravity-cli", "antigravity-oauth-token")
	} else {
		tokenPath = filepath.Join(dir, "agy", "antigravity-oauth-token")
	}
	env := &testEnv{
		dir:       dir,
		tokenPath: tokenPath,
		storeDir:  filepath.Join(dir, "config"),
		raw:       makeCLIToken(t, "one@example.com", "subject-1", "refresh-1"),
	}
	if err := os.MkdirAll(filepath.Dir(env.tokenPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env.tokenPath, env.raw, 0o600); err != nil {
		t.Fatal(err)
	}
	app, _, errOut := env.app("")
	if code := app.Run([]string{"add", "--alias", "one"}); code != 0 {
		t.Fatalf("add one exit = %d, stderr = %s", code, errOut)
	}
	addSecondAccount(t, env, "two@example.com", "subject-2", "refresh-2", "two")
	return env, geminiDir
}

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestRunPassthroughArgsAndHelpBoundaries(t *testing.T) {
	env, _ := newRunTestEnv(t, false)

	var gotBinary string
	var gotArgs []string
	var gotEnv []string

	app, out, errOut := env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) {
		gotBinary = binary
		gotArgs = append([]string(nil), args...)
		gotEnv = append([]string(nil), execEnv...)
		return 0, nil
	}

	args := []string{"run", "two", "--dangerously-skip-permissions", "-p", "hi", "--json", "--no-color", "--help"}
	if code := app.Run(args); code != 0 {
		t.Fatalf("run exit = %d, stderr = %s, stdout = %s", code, errOut, out)
	}
	if app.JSON || app.NoColor {
		t.Errorf("global flags leaked from after run: JSON=%v NoColor=%v", app.JSON, app.NoColor)
	}
	if gotBinary == "" {
		t.Fatal("expected ExecAgy to receive binary name")
	}
	if len(gotArgs) < 2 || gotArgs[0] != "--gemini_dir" {
		t.Fatalf("unexpected agy args: %v", gotArgs)
	}
	wantTail := []string{"--dangerously-skip-permissions", "-p", "hi", "--json", "--no-color", "--help"}
	if strings.Join(gotArgs[2:], "\n") != strings.Join(wantTail, "\n") {
		t.Errorf("passthrough = %v, want %v", gotArgs[2:], wantTail)
	}
	envVals := envMap(gotEnv)
	if envVals["GEMINI_HOME"] != gotArgs[1] {
		t.Errorf("GEMINI_HOME = %q, want %q", envVals["GEMINI_HOME"], gotArgs[1])
	}
	if envVals["AGY_ACP_FORCE_FILE_STORAGE"] != "1" {
		t.Errorf("AGY_ACP_FORCE_FILE_STORAGE = %q, want 1", envVals["AGY_ACP_FORCE_FILE_STORAGE"])
	}
	if envVals["AGY_CLI_DISABLE_AUTO_UPDATE"] != "true" {
		t.Errorf("AGY_CLI_DISABLE_AUTO_UPDATE = %q, want true", envVals["AGY_CLI_DISABLE_AUTO_UPDATE"])
	}
	if envVals["SSH_CONNECTION"] == "" {
		t.Error("expected SSH_CONNECTION fallback to be set")
	}

	// Trailing `--` after selector is stripped cleanly.
	gotArgs = nil
	app, _, errOut = env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) {
		gotArgs = append([]string(nil), args...)
		return 7, nil
	}
	if code := app.Run([]string{"run", "two", "--", "-v"}); code != 7 {
		t.Fatalf("run with -- exit = %d, want 7, stderr = %s", code, errOut)
	}
	if len(gotArgs) != 3 || gotArgs[2] != "-v" {
		t.Errorf("args after -- = %v, want [--gemini_dir <dir> -v]", gotArgs)
	}
}

func TestRunIsolatedProfilesDoNotTouchLiveOrEachOther(t *testing.T) {
	env, geminiDir := newRunTestEnv(t, true)
	settingsPath := filepath.Join(geminiDir, "antigravity-cli", "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"model":"Gemini 4 Hydrogen (High)","gcp":{"project":"stale-proj","location":"us"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	hooksJSON := filepath.Join(geminiDir, "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooksJSON), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hooksJSON, []byte(`{"test":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	skillTarget := filepath.Join(env.dir, "real-skill-src", "my-skill")
	if err := os.MkdirAll(skillTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillTarget, "SKILL.md"), []byte("---\nname: my-skill\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillsDir := filepath.Join(geminiDir, "config", "skills")
	if err := os.MkdirAll(skillsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(skillTarget, filepath.Join(skillsDir, "my-skill")); err != nil {
		t.Fatal(err)
	}

	// Import a GCP account too.
	gcpTokenPath := filepath.Join(env.dir, "gcp.json")
	if err := os.WriteFile(gcpTokenPath, makeCLIToken(t, "gcp@example.com", "subject-gcp", "refresh-gcp"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, _, errOut := env.app("")
	if code := app.Run([]string{"import", gcpTokenPath, "--alias", "gcpacct", "--gcp", "--project", "my-gcp-proj", "--region", "eu"}); code != 0 {
		t.Fatalf("import gcp exit = %d, stderr = %s", code, errOut)
	}

	liveBefore, err := os.ReadFile(env.tokenPath)
	if err != nil {
		t.Fatal(err)
	}

	profileDirs := make(map[string]string)
	for _, alias := range []string{"one", "two", "gcpacct"} {
		app, _, errOut = env.app("")
		app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) {
			profileDirs[alias] = args[1]
			return 0, nil
		}
		if code := app.Run([]string{"run", alias}); code != 0 {
			t.Fatalf("run %s exit = %d, stderr = %s", alias, code, errOut)
		}
	}

	// Live credential must be completely unchanged.
	liveAfter, err := os.ReadFile(env.tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(liveBefore, liveAfter) {
		t.Fatal("live agy credential was modified by run")
	}

	// Each account gets a distinct profile, credential, and installation_id.
	if profileDirs["one"] == profileDirs["two"] || profileDirs["two"] == profileDirs["gcpacct"] {
		t.Fatalf("expected distinct profile dirs, got %+v", profileDirs)
	}
	installIDs := make(map[string]string)
	emails := make(map[string]string)
	for alias, dir := range profileDirs {
		tokRaw, err := os.ReadFile(filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token"))
		if err != nil {
			t.Fatalf("%s token missing: %v", alias, err)
		}
		tf, err := agy.ParseTokenFile(tokRaw)
		if err != nil {
			t.Fatalf("%s token parse error: %v", alias, err)
		}
		emails[alias] = tf.Email()

		id, err := agy.ReadInstallationID(filepath.Join(dir, "antigravity-cli", "installation_id"))
		if err != nil {
			t.Fatalf("%s installation_id error: %v", alias, err)
		}
		installIDs[alias] = id

		if runtime.GOOS != "windows" {
			info, err := os.Stat(filepath.Join(dir, "antigravity-cli", "antigravity-oauth-token"))
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("%s token mode = %v, err = %v", alias, info.Mode().Perm(), err)
			}
		}
	}
	if emails["one"] != "one@example.com" || emails["two"] != "two@example.com" || emails["gcpacct"] != "gcp@example.com" {
		t.Errorf("unexpected emails: %+v", emails)
	}
	if installIDs["one"] == installIDs["two"] || installIDs["two"] == installIDs["gcpacct"] {
		t.Errorf("expected distinct installation IDs, got %+v", installIDs)
	}

	// Consumer profile inherits model but strips stale gcp; GCP profile sets its own gcp.
	var twoSettings map[string]any
	rawTwo, err := os.ReadFile(filepath.Join(profileDirs["two"], "antigravity-cli", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawTwo, &twoSettings); err != nil {
		t.Fatal(err)
	}
	if twoSettings["model"] != "Gemini 4 Hydrogen (High)" {
		t.Errorf("two settings model = %v", twoSettings["model"])
	}
	if _, hasGCP := twoSettings["gcp"]; hasGCP {
		t.Errorf("consumer profile unexpectedly retained gcp: %v", twoSettings["gcp"])
	}

	var gcpSettings map[string]any
	rawGCP, err := os.ReadFile(filepath.Join(profileDirs["gcpacct"], "antigravity-cli", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawGCP, &gcpSettings); err != nil {
		t.Fatal(err)
	}
	gcpBlock, _ := gcpSettings["gcp"].(map[string]any)
	if gcpBlock["project"] != "my-gcp-proj" || gcpBlock["location"] != "eu" {
		t.Errorf("gcp settings block = %+v", gcpBlock)
	}

	// Verify skills dir is a real directory with child symlinks (not a top-level symlink).
	profSkillsDir := filepath.Join(profileDirs["two"], "config", "skills")
	info, err := os.Lstat(profSkillsDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected profile config/skills to be a real directory, info=%v err=%v", info, err)
	}
	if _, err := os.Stat(filepath.Join(profSkillsDir, "my-skill", "SKILL.md")); err != nil {
		t.Fatalf("expected linked skill to resolve: %v", err)
	}
	if _, err := os.Stat(filepath.Join(profileDirs["two"], "config", "hooks.json")); err != nil {
		t.Fatalf("expected linked hooks.json to resolve: %v", err)
	}

	// Empty placeholder mcp_config.json created by agy should be replaced when global mcp_config.json appears.
	profMCP := filepath.Join(profileDirs["two"], "config", "mcp_config.json")
	if err := os.WriteFile(profMCP, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	srcMCP := filepath.Join(geminiDir, "config", "mcp_config.json")
	if err := os.WriteFile(srcMCP, []byte(`{"mcpServers":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	app, _, errOut = env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) { return 0, nil }
	if code := app.Run([]string{"run", "two"}); code != 0 {
		t.Fatalf("re-run two exit = %d, stderr = %s", code, errOut)
	}
	if linfo, err := os.Lstat(profMCP); err != nil || linfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("expected 0-byte placeholder mcp_config.json to be replaced by symlink, linfo=%v err=%v", linfo, err)
	}

	// Removing global skill should prune stale managed symlink in profile.
	if err := os.Remove(filepath.Join(skillsDir, "my-skill")); err != nil {
		t.Fatal(err)
	}
	app, _, errOut = env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) { return 0, nil }
	if code := app.Run([]string{"run", "two"}); code != 0 {
		t.Fatalf("re-run two after skill removal exit = %d, stderr = %s", code, errOut)
	}
	if _, err := os.Lstat(filepath.Join(profSkillsDir, "my-skill")); !os.IsNotExist(err) {
		t.Errorf("expected stale skill symlink removed, err=%v", err)
	}
}

func TestRunTokenSyncAndExpiryValidation(t *testing.T) {
	env, _ := newRunTestEnv(t, false)
	app, _, _ := env.app("")
	reg, _ := app.Store.Load()
	acct := reg.Resolve("two")[0]

	// Seed profile dir with a newer refreshed token from an earlier agy session.
	profileDir := app.Store.ProfileDir(acct.ID)
	cliDir := filepath.Join(profileDir, "antigravity-cli")
	if err := os.MkdirAll(cliDir, 0o700); err != nil {
		t.Fatal(err)
	}
	refreshedDoc := map[string]any{
		"token": map[string]any{
			"access_token":  "access-refreshed-in-profile",
			"token_type":    "Bearer",
			"refresh_token": "refresh-2",
			"expiry":        testNow.Add(4 * time.Hour).Format(time.RFC3339Nano),
		},
		"auth_method": "consumer",
		"id_token":    makeCLIIDToken(t, "two@example.com", "subject-2"),
	}
	refreshedRaw, _ := json.Marshal(refreshedDoc)
	if err := os.WriteFile(filepath.Join(cliDir, "antigravity-oauth-token"), refreshedRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	app, _, errOut := env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) { return 0, nil }
	if code := app.Run([]string{"run", "two"}); code != 0 {
		t.Fatalf("run two exit = %d, stderr = %s", code, errOut)
	}

	storedRaw, err := app.Store.LoadToken(acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	storedTF, err := agy.ParseTokenFile(storedRaw)
	if err != nil {
		t.Fatal(err)
	}
	if storedTF.Token.AccessToken != "access-refreshed-in-profile" {
		t.Errorf("expected store token updated from profile, got %q", storedTF.Token.AccessToken)
	}

	// Expired token without refresh token should fail before running agy.
	expiredPath := filepath.Join(env.dir, "expired.json")
	expiredDoc := map[string]any{
		"token": map[string]any{
			"access_token": "access-only",
			"token_type":   "Bearer",
			"expiry":       testNow.Add(-time.Hour).Format(time.RFC3339Nano),
		},
		"auth_method": "consumer",
		"id_token":    makeCLIIDToken(t, "dead@example.com", "subject-dead"),
	}
	expiredRaw, _ := json.Marshal(expiredDoc)
	if err := os.WriteFile(expiredPath, expiredRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	app, _, errOut = env.app("")
	if code := app.Run([]string{"import", expiredPath, "--alias", "dead"}); code != 0 {
		t.Fatalf("import expired exit = %d, stderr = %s", code, errOut)
	}
	called := false
	app, _, errOut = env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) {
		called = true
		return 0, nil
	}
	if code := app.Run([]string{"run", "dead"}); code == 0 {
		t.Fatal("expected expired token without refresh token to fail")
	}
	if called {
		t.Fatal("ExecAgy should not be called for unusable expired token")
	}
}

func TestRunPreviousAndSubprocess(t *testing.T) {
	env, _ := newRunTestEnv(t, false)

	// No previous yet.
	app, _, errOut := env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) { return 0, nil }
	if code := app.Run([]string{"run", "-"}); code != 1 {
		t.Fatalf("run - without previous exit = %d, stderr = %s", code, errOut)
	}

	// Switch to two -> one becomes previous.
	app, _, errOut = env.app("")
	if code := app.Run([]string{"switch", "two"}); code != 0 {
		t.Fatalf("switch two exit = %d, stderr = %s", code, errOut)
	}

	if runtime.GOOS == "windows" {
		return
	}

	// Real subprocess execution with fake agy script verifying env stripping + argv + exit code.
	fakeAgy := filepath.Join(env.dir, "fake-agy")
	script := "#!/bin/sh\necho \"ARG1=$1 ARG2=$2 ARG3=$3\"\necho \"GEMINI_HOME=$GEMINI_HOME FORCE=$AGY_ACP_FORCE_FILE_STORAGE LEAK=${GEMINI_API_KEY:-clean}\"\nexit 0\n"
	if err := os.WriteFile(fakeAgy, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEMINI_API_KEY", "should-be-stripped")
	t.Setenv("SSH_CONNECTION", "10.0.0.1 1234 10.0.0.2 22")

	app, out, errOut := env.app("")
	if code := app.Run([]string{"run", "--agy", fakeAgy, "-", "--dangerously-skip-permissions"}); code != 0 {
		t.Fatalf("run subprocess exit = %d, stderr = %s", code, errOut)
	}
	output := out.String()
	if !strings.Contains(output, "ARG1=--gemini_dir") || !strings.Contains(output, "ARG3=--dangerously-skip-permissions") {
		t.Errorf("unexpected subprocess args output: %q", output)
	}
	if !strings.Contains(output, "FORCE=1 LEAK=clean") {
		t.Errorf("unexpected subprocess env output: %q", output)
	}

	// Verify existing SSH_CONNECTION was preserved by isolatedRunEnv.
	preserved := envMap(isolatedRunEnv([]string{"SSH_CONNECTION=10.0.0.1 1234 10.0.0.2 22", "GEMINI_API_KEY=bad"}, "/tmp/p"))
	if preserved["SSH_CONNECTION"] != "10.0.0.1 1234 10.0.0.2 22" {
		t.Errorf("SSH_CONNECTION = %q", preserved["SSH_CONNECTION"])
	}
	if _, leaked := preserved["GEMINI_API_KEY"]; leaked {
		t.Error("expected GEMINI_API_KEY removed")
	}
}

func TestRunSharedSessionsAndIsolatedFlag(t *testing.T) {
	env, geminiDir := newRunTestEnv(t, true)
	cliSrc := filepath.Join(geminiDir, "antigravity-cli")
	for _, sub := range []string{"conversations", "brain", "annotations", "presence", "implicit"} {
		if err := os.MkdirAll(filepath.Join(cliSrc, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cliSrc, "history.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 0-byte conversation_summaries.db must NOT be symlinked.
	summaryDB := filepath.Join(cliSrc, "conversation_summaries.db")
	if err := os.WriteFile(summaryDB, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cliSrc, "cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliSrc, "cache", "default_project_id.txt"), []byte("global-proj"), 0o600); err != nil {
		t.Fatal(err)
	}

	var pTwo string
	app, _, errOut := env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) {
		pTwo = args[1]
		return 0, nil
	}
	if code := app.Run([]string{"run", "two"}); code != 0 {
		t.Fatalf("run two exit = %d, stderr = %s", code, errOut)
	}

	for _, sub := range []string{"conversations", "brain", "annotations", "presence", "implicit", "history.jsonl"} {
		info, err := os.Lstat(filepath.Join(pTwo, "antigravity-cli", sub))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("expected %s symlinked, info=%v err=%v", sub, info, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(pTwo, "antigravity-cli", "conversation_summaries.db")); !os.IsNotExist(err) {
		t.Errorf("expected 0-byte conversation_summaries.db not symlinked, err=%v", err)
	}
	// cache/ must stay isolated, never symlinked.
	if info, err := os.Lstat(filepath.Join(pTwo, "antigravity-cli", "cache")); err == nil && info.Mode()&os.ModeSymlink != 0 {
		t.Error("cache/ must not be symlinked")
	}

	// Non-empty conversation_summaries.db gets symlinked on next run.
	if err := os.WriteFile(summaryDB, []byte("SQLite format 3\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, _, errOut = env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) { return 0, nil }
	if code := app.Run([]string{"run", "two"}); code != 0 {
		t.Fatalf("re-run two exit = %d, stderr = %s", code, errOut)
	}
	if info, err := os.Lstat(filepath.Join(pTwo, "antigravity-cli", "conversation_summaries.db")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("expected non-empty conversation_summaries.db symlinked, info=%v err=%v", info, err)
	}

	// --isolated-sessions uses a separate directory and links no session entries.
	var pTwoIso string
	app, _, errOut = env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) {
		pTwoIso = args[1]
		return 0, nil
	}
	if code := app.Run([]string{"run", "--isolated-sessions", "two"}); code != 0 {
		t.Fatalf("run --isolated-sessions two exit = %d, stderr = %s", code, errOut)
	}
	if pTwoIso == pTwo || !strings.HasSuffix(pTwoIso, "-isolated") {
		t.Errorf("expected separate isolated profile dir, got %q (shared=%q)", pTwoIso, pTwo)
	}
	for _, sub := range []string{"conversations", "conversation_summaries.db", "history.jsonl"} {
		if _, err := os.Lstat(filepath.Join(pTwoIso, "antigravity-cli", sub)); !os.IsNotExist(err) {
			t.Errorf("expected %s absent in isolated profile, err=%v", sub, err)
		}
	}

	// Pre-existing local session data in shared profile dir must not be overwritten.
	var pOne string
	app, _, _ = env.app("")
	reg, _ := app.Store.Load()
	oneAcct := reg.Resolve("one")[0]
	oneProf := app.Store.ProfileDir(oneAcct.ID)
	oneLocalDB := filepath.Join(oneProf, "antigravity-cli", "conversation_summaries.db")
	if err := os.MkdirAll(filepath.Dir(oneLocalDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oneLocalDB, []byte("existing-local-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, _, errOut = env.app("")
	app.ExecAgy = func(binary string, args []string, execEnv []string) (int, error) {
		pOne = args[1]
		return 0, nil
	}
	if code := app.Run([]string{"run", "one"}); code != 0 {
		t.Fatalf("run one exit = %d, stderr = %s", code, errOut)
	}
	if pOne != oneProf {
		t.Errorf("pOne = %q, want %q", pOne, oneProf)
	}
	if !strings.Contains(errOut.String(), "local session data") {
		t.Errorf("expected warning for existing local session data, stderr = %q", errOut.String())
	}
	gotLocal, err := os.ReadFile(oneLocalDB)
	if err != nil || string(gotLocal) != "existing-local-db" {
		t.Fatalf("local db modified or lost: %v, %q", err, string(gotLocal))
	}
	if _, err := os.Lstat(filepath.Join(oneProf, "antigravity-cli", "conversations")); !os.IsNotExist(err) {
		t.Errorf("expected conversations not partially symlinked when local session data exists, err=%v", err)
	}
}
