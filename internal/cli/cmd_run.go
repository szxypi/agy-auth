package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/fikrilal/agy-auth/internal/agy"
	"github.com/fikrilal/agy-auth/internal/registry"
)

var removedRunEnvKeys = map[string]bool{
	"GEMINI_HOME":                    true,
	"GEMINI_API_KEY":                 true,
	"GOOGLE_API_KEY":                 true,
	"GOOGLE_APPLICATION_CREDENTIALS": true,
	"GOOGLE_CLOUD_PROJECT":           true,
	"GOOGLE_CLOUD_LOCATION":          true,
	"GOOGLE_CLOUD_QUOTA_PROJECT":     true,
	"GOOGLE_GENAI_USE_VERTEXAI":      true,
	"GCLOUD_PROJECT":                 true,
	"CLOUDSDK_CORE_PROJECT":          true,
	"AGY_ACP_CCPA_PROJECT":           true,
	"AGY_ACP_ENABLE_OAUTH":           true,
	"AGY_ACP_FORCE_FILE_STORAGE":     true,
	"AGY_CLI_DISABLE_AUTO_UPDATE":    true,
	"ELECTRON_RUN_AS_NODE":           true,
	"CHROME_CRASHPAD_PIPE_NAME":      true,
}

var sharedProfileLinks = [][]string{
	{"AGENTS.md"},
	{"GEMINI.md"},
	{"config", "hooks.json"},
	{"config", "hooks"},
	{"config", "plugins"},
	{"config", "config.json"},
	{"config", "skills.json"},
	{"config", "mcp_config.json"},
	{"antigravity-cli", "keybindings.json"},
}

var sharedSessionLinks = []struct {
	segments   []string
	minSizeOne bool
}{
	{segments: []string{"antigravity-cli", "conversations"}},
	{segments: []string{"antigravity-cli", "brain"}},
	{segments: []string{"antigravity-cli", "annotations"}},
	{segments: []string{"antigravity-cli", "presence"}},
	{segments: []string{"antigravity-cli", "implicit"}},
	{segments: []string{"antigravity-cli", "conversation_summaries.db"}, minSizeOne: true},
	{segments: []string{"antigravity-cli", "history.jsonl"}},
}

func (a *App) cmdRun(args []string) int {
	fs := a.newFlagSet("run")
	agyPath := fs.String("agy", "", "agy executable path")
	isolatedSessions := fs.Bool("isolated-sessions", false, "keep sessions isolated per account instead of sharing ~/.gemini/antigravity-cli")
	// Use Go's standard FlagSet.Parse directly (never reorderArgs) so parsing
	// stops at the account query and passes all trailing flags verbatim to agy.
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printCommandHelp("run")
			return 0
		}
		return a.usageFor("run", "%v", err)
	}
	if a.JSON {
		return a.usageFor("run", "run cannot be combined with --json")
	}
	if fs.NArg() == 0 && !a.TTY {
		return a.usageFor("run", "run requires an account query")
	}

	reg, err := a.Store.Load()
	if err != nil {
		return a.failCode("registry_error", "Run `agy-auth status` or `agy-auth path` to check storage.", "could not read the account registry")
	}
	if len(reg.Accounts) == 0 {
		return a.failCode("account_not_found", "Run `agy-auth add` or `agy-auth login` first.", "no stored accounts")
	}

	var account *registry.Account
	var passthrough []string
	switch {
	case fs.NArg() == 0:
		selected, err := a.chooseAccountWithUsage(reg.Accounts, reg.Active, "Select an account to run", accountNumbers(reg))
		if errors.Is(err, errCancelled) {
			fmt.Fprintln(a.Err, "cancelled")
			return 1
		}
		if err != nil {
			return a.failCode("selection_failed", "Run `agy-auth list` and pass a query instead.", "could not select an account")
		}
		account = selected
	case fs.Arg(0) == "-":
		if reg.Previous == "" {
			return a.failCode("previous_not_found", "Switch to another account first, then use `agy-auth run -`.", "no previous account")
		}
		account = reg.FindByID(reg.Previous)
		if account == nil {
			return a.failCode("previous_not_found", "Switch to another account first, then use `agy-auth run -`.", "the previous account is no longer stored")
		}
		passthrough = fs.Args()[1:]
	default:
		selected, code := a.resolveOneWithUsage(reg, fs.Arg(0), "Select an account to run")
		if code != 0 {
			return code
		}
		account = selected
		passthrough = fs.Args()[1:]
	}
	if len(passthrough) > 0 && passthrough[0] == "--" {
		passthrough = passthrough[1:]
	}

	binary, err := resolveRunAgyBinary(*agyPath)
	if err != nil {
		if a.ExecAgy != nil && strings.TrimSpace(*agyPath) == "" && strings.TrimSpace(os.Getenv("AGY_AUTH_AGY_PATH")) == "" {
			binary = "agy"
		} else {
			return a.failCode("agy_not_found", "Pass --agy <path> or set AGY_AUTH_AGY_PATH.", "agy executable not found in PATH")
		}
	}

	profileDir, code := a.prepareRunProfile(account, *isolatedSessions)
	if code != 0 {
		return code
	}

	env := isolatedRunEnv(os.Environ(), profileDir)
	agyArgs := make([]string, 0, 2+len(passthrough))
	agyArgs = append(agyArgs, "--gemini_dir", profileDir)
	agyArgs = append(agyArgs, passthrough...)

	exitCode, err := a.execRunAgy(binary, agyArgs, env)
	if err != nil {
		return a.failCode("exec_failed", "Check that `agy` is executable and supports --gemini_dir.", "could not start agy: %v", err)
	}
	return exitCode
}

func resolveRunAgyBinary(flagPath string) (string, error) {
	binary := strings.TrimSpace(flagPath)
	if binary == "" {
		binary = strings.TrimSpace(os.Getenv("AGY_AUTH_AGY_PATH"))
	}
	if binary == "" {
		return exec.LookPath("agy")
	}
	return exec.LookPath(binary)
}

func (a *App) prepareRunProfile(account *registry.Account, isolatedSessions bool) (string, int) {
	profileDir := a.Store.ProfileDir(account.ID)
	if isolatedSessions {
		profileDir = a.Store.IsolatedProfileDir(account.ID)
	}
	if profileDir == "" {
		return "", a.failCode("registry_error", "Run `agy-auth status` to check storage health.", "invalid account id %q", account.ID)
	}
	cliDir := filepath.Join(profileDir, "antigravity-cli")
	configDir := filepath.Join(profileDir, "config")
	for _, dir := range []string{profileDir, cliDir, configDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", a.failCode("profile_error", "Check permissions for the agy-auth profiles directory.", "could not prepare profile directory %s: %v", dir, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", a.failCode("profile_error", "Check permissions for the agy-auth profiles directory.", "could not secure profile directory %s: %v", dir, err)
		}
	}

	storeRaw, err := a.Store.LoadToken(account.ID)
	if err != nil {
		return "", a.failCode("registry_error", "Run `agy-auth status` to check storage health.", "could not read the stored credential for %s", account.DisplayName())
	}
	storeTF, err := agy.ParseTokenFile(storeRaw)
	if err != nil {
		return "", a.failCode("credential_error", "Remove and re-add the account, or sign in again with `agy-auth login`.", "stored credential for %s is unusable", account.DisplayName())
	}

	tokenPath := filepath.Join(cliDir, "antigravity-oauth-token")
	profRaw, profErr := os.ReadFile(tokenPath)
	effectiveRaw := storeRaw
	effectiveTF := storeTF
	if profErr == nil {
		if profTF, parseErr := agy.ParseTokenFile(profRaw); parseErr == nil && sameRunTokenIdentity(storeTF, profTF) {
			if tokenNewer(profTF, storeTF) {
				effectiveRaw = profRaw
				effectiveTF = profTF
				if saveErr := a.Store.SaveToken(account.ID, profRaw); saveErr != nil {
					a.warn("could not sync refreshed credential back to store: %v", saveErr)
				}
			}
		}
	}

	now := a.now()
	if effectiveTF.Expired(now) && !effectiveTF.HasRefreshToken() {
		return "", a.failCode("credential_error", "Sign in again with `agy-auth login`.", "%s has an expired access token and no refresh token", account.DisplayName())
	}
	if !effectiveTF.HasRefreshToken() {
		a.warn("this snapshot has no refresh token; it will stop working when the access token expires")
	}

	if !bytes.Equal(profRaw, effectiveRaw) {
		if err := agy.WriteFileAtomic(tokenPath, effectiveRaw, 0o600); err != nil {
			return "", a.failCode("credential_write_failed", "Check permissions for the agy-auth profiles directory.", "could not write profile credential: %v", err)
		}
	} else if err := os.Chmod(tokenPath, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
		a.warn("could not set permissions on profile credential: %v", err)
	}

	effectiveAuth := effectiveTF.AuthMethod
	if effectiveAuth == "" {
		effectiveAuth = account.AuthMethod
	}
	effectiveProject := strings.TrimSpace(effectiveTF.ProjectID)
	if effectiveProject == "" {
		effectiveProject = strings.TrimSpace(account.ProjectID)
	}
	effectiveRegion := strings.TrimSpace(effectiveTF.Region)
	if effectiveRegion == "" {
		effectiveRegion = strings.TrimSpace(account.Region)
	}

	profileSettingsPath := filepath.Join(cliDir, "settings.json")
	if a.Storage != nil {
		if err := agy.SeedSettingsIfMissing(profileSettingsPath, a.Storage.SettingsFile()); err != nil {
			a.warn("settings seed: %v", err)
		}
	}
	if err := agy.SyncSettings(profileSettingsPath, effectiveAuth, effectiveProject, effectiveRegion); err != nil {
		a.warn("settings: %v", err)
	}

	if err := a.ensureProfileInstallationID(account.ID, cliDir); err != nil {
		a.warn("could not set profile installation id: %v", err)
	}

	if srcGemini := a.sourceGeminiDir(); srcGemini != "" {
		a.linkProfileUserConfig(profileDir, srcGemini)
		if !isolatedSessions {
			a.linkProfileSharedSessions(profileDir, srcGemini)
		}
	}
	return profileDir, 0
}

func sameRunTokenIdentity(stored, profile *agy.TokenFile) bool {
	if stored == nil || profile == nil {
		return false
	}
	if stored.Token.RefreshToken != "" && profile.Token.RefreshToken != "" &&
		stored.Token.RefreshToken != profile.Token.RefreshToken {
		return false
	}
	storedSub := stored.Subject()
	profileSub := profile.Subject()
	if storedSub != "" && profileSub != "" && storedSub != profileSub {
		return false
	}
	if storedSub == "" || profileSub == "" {
		storedEmail := stored.Email()
		profileEmail := profile.Email()
		if storedEmail != "" && profileEmail != "" && !strings.EqualFold(storedEmail, profileEmail) {
			return false
		}
		if storedEmail == "" && profileEmail == "" && stored.Fingerprint() != profile.Fingerprint() {
			return false
		}
	}
	storedGCP := strings.EqualFold(strings.TrimSpace(stored.AuthMethod), agy.AuthMethodGCP) || strings.TrimSpace(stored.ProjectID) != ""
	profileGCP := strings.EqualFold(strings.TrimSpace(profile.AuthMethod), agy.AuthMethodGCP) || strings.TrimSpace(profile.ProjectID) != ""
	if storedGCP != profileGCP {
		return false
	}
	if storedGCP && !strings.EqualFold(strings.TrimSpace(stored.ProjectID), strings.TrimSpace(profile.ProjectID)) {
		return false
	}
	return true
}

func tokenNewer(candidate, baseline *agy.TokenFile) bool {
	candExpiry, candOK := candidate.ExpiryTime()
	if !candOK {
		return false
	}
	baseExpiry, baseOK := baseline.ExpiryTime()
	if !baseOK {
		return true
	}
	return candExpiry.After(baseExpiry)
}

func (a *App) ensureProfileInstallationID(accountID, cliDir string) error {
	installPath := filepath.Join(cliDir, agy.InstallationFileName)
	id, err := a.Store.LoadInstallationID(accountID)
	if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, agy.ErrInvalidInstallationID) {
		return err
	}
	if id == "" {
		if existing, readErr := agy.ReadInstallationID(installPath); readErr == nil && existing != "" {
			owner, ownerErr := a.Store.InstallationOwner(existing)
			if ownerErr == nil && (owner == "" || owner == accountID) {
				id = existing
			}
		}
	}
	if id == "" {
		id, err = agy.NewInstallationID()
		if err != nil {
			return err
		}
	}
	if err := a.Store.SaveInstallationID(accountID, id); err != nil {
		return err
	}
	return agy.WriteInstallationID(installPath, id)
}

func (a *App) sourceGeminiDir() string {
	if a.Storage == nil || a.Storage.FilePath == "" {
		return ""
	}
	cliDir := filepath.Dir(a.Storage.FilePath)
	if filepath.Base(cliDir) != "antigravity-cli" {
		return ""
	}
	return filepath.Dir(cliDir)
}

func (a *App) linkProfileUserConfig(profileDir, srcGemini string) {
	for _, segments := range sharedProfileLinks {
		src := filepath.Join(append([]string{srcGemini}, segments...)...)
		dst := filepath.Join(append([]string{profileDir}, segments...)...)
		if err := linkSharedEntry(dst, src); err != nil {
			a.warn("link %s: %v", filepath.Join(segments...), err)
		}
	}
	for _, segments := range [][]string{
		{"config", "skills"},
		{"antigravity-cli", "skills"},
	} {
		src := filepath.Join(append([]string{srcGemini}, segments...)...)
		dst := filepath.Join(append([]string{profileDir}, segments...)...)
		if err := syncSkillDirLinks(dst, src); err != nil {
			a.warn("link %s: %v", filepath.Join(segments...), err)
		}
	}
}

// linkProfileSharedSessions symlinks conversation stores from ~/.gemini/antigravity-cli
// into the profile so accounts share conversation history (/resume, --conversation)
// while keeping credentials, settings, installation_id, and cache/ (including per-account -c) isolated.
func (a *App) linkProfileSharedSessions(profileDir, srcGemini string) {
	for _, item := range sharedSessionLinks {
		dst := filepath.Join(append([]string{profileDir}, item.segments...)...)
		if hasNonEmptyLocalEntry(dst) {
			a.warn("profile already has local session data at %s; keeping sessions isolated (pass --isolated-sessions to silence)", dst)
			return
		}
	}
	for _, item := range sharedSessionLinks {
		src := filepath.Join(append([]string{srcGemini}, item.segments...)...)
		dst := filepath.Join(append([]string{profileDir}, item.segments...)...)
		if item.minSizeOne {
			info, err := os.Stat(src)
			if err != nil || info.IsDir() || info.Size() == 0 {
				removeDanglingSymlink(dst)
				continue
			}
		}
		if err := linkSharedEntry(dst, src); err != nil {
			a.warn("link %s: %v", filepath.Join(item.segments...), err)
		}
	}
}

func hasNonEmptyLocalEntry(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if !info.IsDir() {
		return info.Size() > 0
	}
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) > 0
}

func linkSharedEntry(dst, src string) error {
	absSrc, absErr := filepath.Abs(src)
	if absErr == nil {
		src = absSrc
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			removeDanglingSymlink(dst)
			return nil
		}
		return err
	}

	if info, lerr := os.Lstat(dst); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			target, rerr := os.Readlink(dst)
			if rerr == nil {
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(dst), target)
				}
				if filepath.Clean(target) == filepath.Clean(src) {
					return nil
				}
			}
			if err := os.Remove(dst); err != nil {
				return err
			}
		} else if !info.IsDir() && info.Size() == 0 {
			if err := os.Remove(dst); err != nil {
				return err
			}
		} else if info.IsDir() {
			entries, derr := os.ReadDir(dst)
			if derr == nil && len(entries) == 0 {
				if err := os.Remove(dst); err != nil {
					return err
				}
			} else {
				return nil
			}
		} else {
			return nil
		}
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return lerr
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if err := os.Symlink(src, dst); err != nil {
		if runtime.GOOS == "windows" && !srcInfo.IsDir() {
			raw, rerr := os.ReadFile(src)
			if rerr == nil {
				return agy.WriteFileAtomic(dst, raw, 0o600)
			}
		}
		return err
	}
	return nil
}

// syncSkillDirLinks populates dstDir as a real directory whose children symlink
// to the resolved entries of srcDir. agy ignores a top-level skills symlink.
func syncSkillDirLinks(dstDir, srcDir string) error {
	srcInfo, err := os.Stat(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			pruneBrokenSkillSymlinks(dstDir, srcDir, nil)
			return nil
		}
		return err
	}
	if !srcInfo.IsDir() {
		return nil
	}

	if info, lerr := os.Lstat(dstDir); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 || (!info.IsDir() && info.Size() == 0) {
			if err := os.Remove(dstDir); err != nil {
				return err
			}
		} else if !info.IsDir() {
			return nil
		}
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return lerr
	}

	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dstDir, 0o700); err != nil {
		return err
	}

	absSrcDir, err := filepath.Abs(srcDir)
	if err != nil {
		absSrcDir = srcDir
	}
	srcEntries, err := os.ReadDir(absSrcDir)
	if err != nil {
		return err
	}
	expected := make(map[string]string, len(srcEntries))
	for _, entry := range srcEntries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		srcEntry := filepath.Join(absSrcDir, name)
		resolvedInfo, err := os.Stat(srcEntry)
		if err != nil {
			continue
		}
		if !resolvedInfo.IsDir() && !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		expected[name] = srcEntry
	}

	pruneBrokenSkillSymlinks(dstDir, absSrcDir, expected)

	for name, target := range expected {
		if err := linkSharedEntry(filepath.Join(dstDir, name), target); err != nil {
			return err
		}
	}
	return nil
}

func pruneBrokenSkillSymlinks(dstDir, srcDir string, expected map[string]string) {
	entries, err := os.ReadDir(dstDir)
	if err != nil {
		return
	}
	cleanSrcPrefix := filepath.Clean(srcDir) + string(filepath.Separator)
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		name := entry.Name()
		dstPath := filepath.Join(dstDir, name)
		if _, statErr := os.Stat(dstPath); statErr != nil {
			_ = os.Remove(dstPath)
			continue
		}
		if expected != nil {
			if _, ok := expected[name]; ok {
				continue
			}
			target, rerr := os.Readlink(dstPath)
			if rerr != nil {
				continue
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(dstDir, target)
			}
			if strings.HasPrefix(filepath.Clean(target), cleanSrcPrefix) {
				_ = os.Remove(dstPath)
			}
		}
	}
}

func removeDanglingSymlink(path string) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return
	}
	if _, statErr := os.Stat(path); statErr != nil {
		_ = os.Remove(path)
	}
}

func isolatedRunEnv(baseEnv []string, profileDir string) []string {
	result := make([]string, 0, len(baseEnv)+4)
	hasSSHConnection := false
	for _, entry := range baseEnv {
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(key)
		if removedRunEnvKeys[upper] {
			continue
		}
		if upper == "SSH_CONNECTION" && val != "" {
			hasSSHConnection = true
		}
		result = append(result, entry)
	}
	if !hasSSHConnection {
		result = append(result, "SSH_CONNECTION=127.0.0.1 0 127.0.0.1 0")
	}
	return append(result,
		"GEMINI_HOME="+profileDir,
		"AGY_ACP_FORCE_FILE_STORAGE=1",
		"AGY_CLI_DISABLE_AUTO_UPDATE=true",
	)
}

func (a *App) execRunAgy(binary string, args []string, env []string) (int, error) {
	if a.ExecAgy != nil {
		return a.ExecAgy(binary, args, env)
	}
	return runAgyProcess(a, binary, args, env)
}

func runAgySubprocess(a *App, binary string, args []string, env []string) (int, error) {
	cmd := exec.Command(binary, args...)
	cmd.Env = env
	if a.DirectStdio {
		cmd.Stdin = a.StdinFile
		cmd.Stdout = a.StdoutFile
		cmd.Stderr = a.StderrFile
	} else {
		cmd.Stdin = a.In
		cmd.Stdout = a.Out
		cmd.Stderr = a.Err
	}
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 1, err
}
