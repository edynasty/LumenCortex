package exp002r

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

const (
	stagePythonBinary    = "/Library/Frameworks/Python.framework/Versions/3.11/bin/python3.11"
	stagePythonLibrary   = "/Library/Frameworks/Python.framework/Versions/3.11/Python"
	stagePythonVersion   = "3.11.9"
	stagePythonSHA       = "4e28e811a89aeac6eed668ae641c7f85f5831e42e8dc6cd9a85a3bcc032ec46a"
	stageLibrarySHA      = "a2909857658602ef7df5918adbba48ecb8f103fc98d4f52fefd4e6d815941b52"
	stageStdlibSHA       = "8588c08c378a137d8984a50c572a38a8a8db991bd8ce6beec27c05f1c2f32a37"
	stageOSBuild         = "26A434"
	stageUnittestCommand = "python3 -B -m unittest discover -s tests"
)

type StageEnvironment struct {
	OS              string `json:"os"`
	Arch            string `json:"arch"`
	PythonPath      string `json:"pythonPath"`
	PythonVersion   string `json:"pythonVersion"`
	PythonSHA256    string `json:"pythonSha256"`
	FrameworkSHA256 string `json:"frameworkSha256"`
	StdlibSHA256    string `json:"stdlibSha256"`
	OSBuild         string `json:"osBuild"`
	Fingerprint     string `json:"fingerprint"`
}

func stageStdlibDigest(root string) (string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "__pycache__" || d.Name() == "site-packages" {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(p); ext == ".py" || ext == ".so" {
			rel, e := filepath.Rel(root, p)
			if e != nil {
				return e
			}
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	slices.Sort(files)
	manifest := sha256.New()
	h := sha256.New()
	for _, rel := range files {
		f, e := os.Open(filepath.Join(root, rel))
		if e != nil {
			return "", e
		}
		h.Reset()
		_, e = io.Copy(h, f)
		_ = f.Close()
		if e != nil {
			return "", e
		}
		fmt.Fprintf(manifest, "%s\x00%x\n", rel, h.Sum(nil))
	}
	return hex.EncodeToString(manifest.Sum(nil)), nil
}

func checkStagePython(path, library string) (StageEnvironment, error) {
	var e StageEnvironment
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return e, errors.New("frozen Stage 1 requires darwin/arm64")
	}
	for _, pin := range []struct{ path, hash string }{{path, stagePythonSHA}, {library, stageLibrarySHA}} {
		f, err := os.Open(pin.path)
		if err != nil {
			return e, err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		_ = f.Close()
		if err != nil {
			return e, err
		}
		if hex.EncodeToString(h.Sum(nil)) != pin.hash {
			return e, errors.New("Python binary or framework differs from frozen 3.11.9 manifest")
		}
	}
	cmd := exec.Command(path, "-I", "-B", "-S", "--version")
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC"}
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "Python "+stagePythonVersion {
		return e, errors.New("interpreter version does not match frozen manifest")
	}
	build := exec.Command("/usr/bin/sw_vers", "-buildVersion")
	build.Env = []string{"LC_ALL=C"}
	data, err := build.Output()
	if err != nil || strings.TrimSpace(string(data)) != stageOSBuild {
		return e, errors.New("Darwin build differs from Stage 1 manifest")
	}
	stdlib, err := stageStdlibDigest(filepath.Join(filepath.Dir(library), "lib", "python3.11"))
	if err != nil {
		return e, err
	}
	if stdlib != stageStdlibSHA {
		return e, errors.New("Python standard library differs from frozen manifest")
	}
	e = StageEnvironment{OS: runtime.GOOS, OSBuild: stageOSBuild, Arch: runtime.GOARCH, PythonPath: path, PythonVersion: stagePythonVersion, PythonSHA256: stagePythonSHA, FrameworkSHA256: stageLibrarySHA, StdlibSHA256: stdlib}
	e.Fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{"exp002r.environment.v2", e.OS, e.OSBuild, e.Arch, path, e.PythonVersion, e.PythonSHA256, e.FrameworkSHA256, e.StdlibSHA256, "TZ=UTC", "LC_ALL=C", "-I -B -S"}, "\x00"))))
	return e, nil
}

// System-owned executable/framework, outside all mutable trial roots. Verify once per runner process.
var frozenStageEnvironment = sync.OnceValues(func() (StageEnvironment, error) { return checkStagePython(stagePythonBinary, stagePythonLibrary) })

func stagePythonPath() (string, error) { e, err := frozenStageEnvironment(); return e.PythonPath, err }

// unittest is a public workspace tool, never the verifier. Use its real discovery, tests and
// result object. Project semantic output directly at the runner; keep wall time in the host ledger.
// Nothing in a file, traceback, test message or arbitrary command's stdout is regex-normalized.
const stageUnittestRunner = `import os, sys, traceback, unittest
root = os.getcwd()
sys.path.insert(0, root)

class WorkspaceResult(unittest.TextTestResult):
    def _exc_info_to_string(self, err, test):
        typ, value, tb = err
        tb = self._clean_tracebacks(typ, value, tb, test)
        trace = traceback.TracebackException(typ, value, tb, capture_locals=False)
        todo = [trace]
        while todo:
            item = todo.pop()
            for frame in item.stack:
                if frame.filename.startswith(root + os.sep):
                    _ = frame.line  # Cache original source before projecting the frame's filename.
                    frame.filename = "/workspace/" + os.path.relpath(frame.filename, root)
            todo.extend(x for x in (item.__cause__, item.__context__) if x is not None)
            todo.extend(getattr(item, "exceptions", None) or ())
        return "".join(trace.format())

suite = unittest.defaultTestLoader.discover("tests")
runner = unittest.TextTestRunner(stream=sys.stderr, resultclass=WorkspaceResult)
result = runner._makeResult()
unittest.signals.registerResult(result)
result.startTestRun()
try:
    suite(result)
finally:
    result.stopTestRun()
if result.showAll or result.dots:
    result.stream.writeln()
result.printErrors()
print("Ran", result.testsRun, "test(s)", file=sys.stderr)
print("OK" if result.wasSuccessful() else "FAILED", file=sys.stderr)
sys.exit(0 if result.wasSuccessful() else 1)`

func stageUnittestArgs() []string { return []string{"-I", "-B", "-S", "-c", stageUnittestRunner} }
