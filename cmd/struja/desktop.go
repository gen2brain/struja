package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

//go:embed dist/linux/io.github.gen2brain.struja.desktop
var desktopEntry string

func dataDir() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share"), nil
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return exe, nil
}

// execQuote quotes path for the Exec key of a desktop entry when it needs it.
func execQuote(path string) string {
	if !strings.ContainsAny(path, " \t\n\"'\\`$<>~|&;*?#()") {
		return path
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + r.Replace(path) + `"`
}

func installPaths() (desktop, icon string, err error) {
	dir, err := dataDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(dir, "applications", appID+".desktop"),
		filepath.Join(dir, "icons", "hicolor", "scalable", "apps", appID+".svg"), nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// install adds the application to the desktop menu of the user.
func install() error {
	desktop, icon, err := installPaths()
	if err != nil {
		return err
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	if err := writeFile(icon, svgApp); err != nil {
		return err
	}
	return writeFile(desktop, []byte(strings.Replace(desktopEntry, "\nExec=struja\n", "\nExec="+execQuote(exe)+"\n", 1)))
}

// uninstall removes what install added.
func uninstall() error {
	desktop, icon, err := installPaths()
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range []string{desktop, icon} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// helperBinary finds strujad next to this executable, in ../share/struja from it, or on PATH.
func helperBinary() (string, error) {
	if exe, err := executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, p := range []string{filepath.Join(dir, "strujad"), filepath.Join(dir, "..", "share", "struja", "strujad")} {
			if _, err := os.Stat(p); err == nil {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath("strujad"); err == nil {
		return p, nil
	}
	return "", errors.New("strujad not found next to struja or on PATH; install it with go install github.com/gen2brain/struja/cmd/strujad@latest")
}

// runHelper runs strujad with command ("install" or "uninstall"), which needs root.
func runHelper(command string) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("%s-helper needs root: sudo %s %s-helper", command, filepath.Base(os.Args[0]), command)
	}
	p, err := helperBinary()
	if err != nil {
		return err
	}
	return syscall.Exec(p, []string{p, command}, os.Environ())
}
