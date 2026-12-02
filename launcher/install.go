package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var installLockTimeout = 2 * time.Hour

// uvEnv: the environment for every uv call (contract).
func (l *Launcher) uvEnv() []string {
	return withEnv(os.Environ(), map[string]string{
		"UV_SYSTEM_CERTS":       "1", // OS trust store: university TLS-inspecting proxies
		"UV_NATIVE_TLS":         "1", // the same for uv < 0.11 (deprecated name)
		"UV_PYTHON_INSTALL_DIR": l.P.PythonInstallDir(),
	})
}

// withEnv: env with the given keys replaced (case-insensitively on Windows); "" removes a key.
func withEnv(env []string, set map[string]string) []string {
	out := make([]string, 0, len(env)+len(set))
	for _, kv := range env {
		k := kv
		if i := strings.Index(kv, "="); i > 0 {
			k = kv[:i]
		}
		drop := false
		for s := range set {
			if k == s || (runtime.GOOS == "windows" && strings.EqualFold(k, s)) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	for k, v := range set {
		if v != "" {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func (l *Launcher) runUV(args ...string) error {
	cmd := exec.Command(l.uv, args...)
	cmd.Stdout, cmd.Stderr = l.Out, l.Out
	cmd.Env = l.uvEnv()
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("uv %s failed: %w", strings.Join(args[:min(2, len(args))], " "), err)
	}
	return nil
}

// lockKey: which lock a version folder needs, from its own interpreter (spec section 7: never guessed).
func lockKey(py string) (string, error) {
	out, err := exec.Command(py, "-P", "-c", "import sysconfig; print(sysconfig.get_platform())").Output()
	if err != nil {
		return "", fmt.Errorf("the new Python does not run: %w", err)
	}
	plat := strings.TrimSpace(string(out))
	switch {
	case plat == "win-amd64":
		return "lock-windows-x86_64", nil
	case strings.HasPrefix(plat, "macosx-") && strings.HasSuffix(plat, "-arm64"):
		return "lock-macos-arm64", nil
	case strings.HasPrefix(plat, "macosx-") && strings.HasSuffix(plat, "-x86_64"):
		return "lock-macos-x86_64", nil
	}
	return "", fmt.Errorf("kerncount has no dependency lock for platform %q", plat)
}

// installVersion: the contract's install sequence into <envs>/<v> (first install and repair). Any leftover folder
// for v is removed first. refresh = repair mode (cache bypassed, everything re-downloaded and re-checked).
func (l *Launcher) installVersion(v string, refresh, requireStardist bool) error {
	if l.uv == "" {
		return l.uvErr
	}
	dir := l.P.VersionDir(v)
	if err := trashDir(dir); err != nil {
		return fmt.Errorf("cannot replace the old installation: %w (close other kerncount windows, then try again)", err)
	}
	rel, err := l.ensureRelease(v)
	if err != nil {
		return err
	}
	wheel, err := l.ensureAsset(rel, "wheel")
	if err != nil {
		return err
	}
	l.logEvent("install-start", fmt.Sprintf("%s refresh=%v", v, refresh))
	l.printf("\n[1/5] uv python install %s\n", rel.Python)
	if err := l.runUV("python", "install", rel.Python); err != nil {
		return err
	}
	l.printf("\n[2/5] uv venv\n")
	if err := l.runUV("venv", "--python", rel.Python, dir); err != nil {
		return err
	}
	py := pythonIn(dir)
	key, err := lockKey(py)
	if err != nil {
		return err
	}
	lock, err := l.ensureAsset(rel, key)
	if err != nil {
		return err
	}
	l.printf("\n[3/5] uv pip sync (dependencies)\n")
	sync := []string{"pip", "sync", "--python", py, "--require-hashes"}
	if refresh {
		sync = append(sync, "--refresh")
	}
	if err := l.runUV(append(sync, lock)...); err != nil {
		return err
	}
	l.printf("\n[4/5] uv pip install (kerncount %s)\n", v)
	inst := []string{"pip", "install", "--python", py, "--no-deps"}
	if refresh {
		inst = append(inst, "--reinstall", "--refresh")
	}
	if err := l.runUV(append(inst, wheel)...); err != nil {
		return err
	}
	l.printf("\n[5/5] checking the installation (every file + a short test run)...\n")
	fin := []string{"-P", "-m", "kerncount.update.finalize", "--lock", lock, "--wheel", wheel}
	if requireStardist {
		fin = append(fin, "--require-stardist")
	}
	cmd := exec.Command(py, fin...)
	var stderr bytes.Buffer
	cmd.Stdout = l.Out
	cmd.Stderr = io.MultiWriter(l.Out, &stderr)
	cmd.Env = withEnv(os.Environ(), map[string]string{"PYTHONIOENCODING": "utf-8", "KERNCOUNT_HOME": l.P.Home,
		"KERNCOUNT_ENVS": l.P.Envs, "KERNCOUNT_MODELS": l.P.ModelsDir(), "KERNCOUNT_UV": l.uv})
	if err := cmd.Run(); err != nil {
		msg := firstLine(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("the installation check failed: %s", msg)
	}
	if _, err := readReady(dir); err != nil {
		return fmt.Errorf("the installation check did not mark kerncount %s ready: %w", v, err)
	}
	l.logEvent("install-ready", v)
	return nil
}

func firstLine(s string) string {
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		if t := strings.TrimSpace(sc.Text()); t != "" {
			return t
		}
	}
	return ""
}

// warnIfNoStardist: today's message when TensorFlow does not load (VC++ runtime on Windows).
func (l *Launcher) warnIfNoStardist(v string) {
	r, err := readReady(l.P.VersionDir(v))
	if err != nil || r.Selftest.Stardist == nil || *r.Selftest.Stardist {
		return
	}
	l.printf("\nWARNING: TensorFlow does not load. kerncount still opens, and the 'classical' detector works\n")
	l.printf("(Settings -> Finding nuclei -> Detector).\n")
	if runtime.GOOS == "windows" {
		l.printf("For the recommended StarDist detector, this PC needs the Microsoft Visual C++ Redistributable\n")
		l.printf("(ask IT): https://aka.ms/vs/17/release/vc_redist.x64.exe\n")
	}
	time.Sleep(l.warnPause)
}
