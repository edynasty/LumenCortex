package exp002r

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrSandboxUnavailable is returned fail-closed when the OS kernel sandbox runtime cannot be enforced.
var ErrSandboxUnavailable = errors.New("OS kernel sandbox (macOS Seatbelt /usr/bin/sandbox-exec) unavailable; refusing unsandboxed execution")

const seatbeltBinary = "/usr/bin/sandbox-exec"

// SandboxConfig describes the OS-enforced isolation backend for Agent bash and external Verifier.
type SandboxInfo struct {
	Backend        string `json:"backend"`
	BinaryPath     string `json:"binaryPath"`
	NetworkBlocked bool   `json:"networkBlocked"`
	DefaultDeny    bool   `json:"defaultDeny"`
}

// CurrentSandboxInfo verifies that the OS kernel sandbox is available and fails closed otherwise.
func CurrentSandboxInfo() (SandboxInfo, error) {
	if runtime.GOOS != "darwin" {
		return SandboxInfo{}, fmt.Errorf("%w: unsupported OS %s (expected darwin sandbox-exec)", ErrSandboxUnavailable, runtime.GOOS)
	}
	if _, err := os.Stat(seatbeltBinary); err != nil {
		return SandboxInfo{}, fmt.Errorf("%w: %v", ErrSandboxUnavailable, err)
	}
	return SandboxInfo{
		Backend:        "macos_seatbelt_sandbox_exec",
		BinaryPath:     seatbeltBinary,
		NetworkBlocked: true,
		DefaultDeny:    true,
	}, nil
}

func resolveRealPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// If leaf doesn't exist yet, resolve parent dir.
		parentRes, perr := filepath.EvalSymlinks(filepath.Dir(abs))
		if perr != nil {
			return "", err
		}
		return filepath.Join(parentRes, filepath.Base(abs)), nil
	}
	return resolved, nil
}

func quoteSeatbeltPath(p string) string {
	escaped := strings.ReplaceAll(p, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

const seatbeltCommonHeader = `(version 1)
(deny default)
(allow process-exec)
(allow process-fork)
(allow process-info* (target same-sandbox))
(allow signal (target same-sandbox))
(allow sysctl-read)
(allow file-read-metadata)
(allow file-map-executable
  (subpath "/bin")
  (subpath "/sbin")
  (subpath "/usr")
  (subpath "/System")
  (subpath "/Library/Frameworks/Python.framework")
  (subpath "/Library/Developer/CommandLineTools")
  (subpath "/Applications/Xcode.app/Contents")
  (literal "/Library/Preferences/com.apple.dt.Xcode.plist")
  (subpath "/opt/homebrew")
)
(allow file-read*
  (literal "/")
  (subpath "/bin")
  (subpath "/sbin")
  (subpath "/usr")
  (subpath "/System")
  (subpath "/Library/Frameworks/Python.framework")
  (subpath "/Library/Developer/CommandLineTools")
  (subpath "/Applications/Xcode.app/Contents")
  (literal "/Library/Preferences/com.apple.dt.Xcode.plist")
  (subpath "/opt/homebrew")
  (subpath "/private/etc")
  (subpath "/private/var/db/dyld")
  (subpath "/dev")
  (literal "/var")
  (literal "/private/var")
)
(allow file-write*
  (literal "/dev/null")
  (literal "/dev/zero")
  (literal "/dev/tty")
)
`

// BuildAgentSeatbeltProfile generates a default-deny macOS Seatbelt profile for ONE arm's bash tool:
//   - Read+write ONLY inside the arm's own WorkspaceDir, ArmHomeDir, and ArmTmpDir;
//   - Zero read/list/write access to verifiers/, reference_patches/, sibling arms, proxy state, or host /Users;
//   - (deny network*) enforced at the OS kernel level (blocks external AND loopback sockets!).
func BuildAgentSeatbeltProfile(workspaceDir, armHomeDir, armTmpDir string) (string, error) {
	wsReal, err := resolveRealPath(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("resolve sandbox workspaceDir: %w", err)
	}
	homeReal, err := resolveRealPath(armHomeDir)
	if err != nil {
		return "", fmt.Errorf("resolve sandbox armHomeDir: %w", err)
	}
	tmpReal, err := resolveRealPath(armTmpDir)
	if err != nil {
		return "", fmt.Errorf("resolve sandbox armTmpDir: %w", err)
	}
	var b strings.Builder
	b.WriteString(seatbeltCommonHeader)
	b.WriteString("(allow file-read* file-write*\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(wsReal) + ")\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(homeReal) + ")\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(tmpReal) + ")\n")
	b.WriteString(")\n")
	b.WriteString("(deny network*)\n")
	return b.String(), nil
}

// BuildVerifierSeatbeltProfile generates a separate default-deny macOS Seatbelt profile for external
// Verifier execution:
//   - Read-only access to the single target workspaceDir AND the single verifierScriptFile (literal);
//   - Write access ONLY to verifierTmpDir (NEVER mutates target workspace or host paths);
//   - Zero access to sibling arms, reference_patches/, proxy state, or host credentials;
//   - (deny network*) enforced at the OS kernel level!
func BuildVerifierSeatbeltProfile(workspaceDir, verifierScriptFile, verifierTmpDir string) (string, error) {
	wsReal, err := resolveRealPath(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("resolve verifier workspaceDir: %w", err)
	}
	verReal, err := resolveRealPath(verifierScriptFile)
	if err != nil {
		return "", fmt.Errorf("resolve verifierScriptFile: %w", err)
	}
	tmpReal, err := resolveRealPath(verifierTmpDir)
	if err != nil {
		return "", fmt.Errorf("resolve verifierTmpDir: %w", err)
	}
	var b strings.Builder
	b.WriteString(seatbeltCommonHeader)
	b.WriteString("(allow file-read*\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(wsReal) + ")\n")
	b.WriteString("  (literal " + quoteSeatbeltPath(verReal) + ")\n")
	b.WriteString(")\n")
	b.WriteString("(allow file-read* file-write*\n")
	b.WriteString("  (subpath " + quoteSeatbeltPath(tmpReal) + ")\n")
	b.WriteString(")\n")
	b.WriteString("(deny network*)\n")
	return b.String(), nil
}

// wrapWithSeatbelt returns ("/usr/bin/sandbox-exec", ["-p", profile, name, args...]) after verifying
// that the OS kernel sandbox binary is present (fail-closed!).
func wrapWithSeatbelt(profile, name string, args ...string) (string, []string, error) {
	if _, err := CurrentSandboxInfo(); err != nil {
		return "", nil, err
	}
	wrappedArgs := make([]string, 0, len(args)+3)
	wrappedArgs = append(wrappedArgs, "-p", profile, name)
	wrappedArgs = append(wrappedArgs, args...)
	return seatbeltBinary, wrappedArgs, nil
}
