package main

import (
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/godbus/dbus/v5"
)

//go:embed dist
var dist embed.FS

const (
	installBinary  = "/usr/local/libexec/strujad"
	installService = "/usr/local/share/dbus-1/system-services/" + busName + ".service"
	installConf    = "/etc/dbus-1/system.d/" + busName + ".conf"
	installPolicy  = "/usr/share/polkit-1/actions/io.github.gen2brain.struja.policy"
)

func writeFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func copyExecutable(dst string) error {
	src, err := os.Executable()
	if err != nil {
		return err
	}
	if src, err = filepath.EvalSymlinks(src); err != nil {
		return err
	}
	if src == dst {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	return writeFile(dst, data, 0o755)
}

type installFile struct {
	path string
	data []byte
}

// install copies the helper to /usr/local/libexec and registers it with D-Bus and polkit.
func install() error {
	if os.Geteuid() != 0 {
		return errors.New("install must run as root")
	}
	if err := copyExecutable(installBinary); err != nil {
		return err
	}
	service, err := dist.ReadFile("dist/" + busName + ".service")
	if err != nil {
		return err
	}
	var lines []string
	for line := range strings.SplitSeq(string(service), "\n") {
		switch {
		case strings.HasPrefix(line, "Exec="):
			line = "Exec=" + installBinary
		case strings.HasPrefix(line, "SystemdService="):
			continue
		}
		lines = append(lines, line)
	}
	files := []installFile{{installService, []byte(strings.Join(lines, "\n"))}}
	for _, f := range []struct{ src, dst string }{
		{"dist/" + busName + ".conf", installConf},
		{"dist/io.github.gen2brain.struja.policy", installPolicy},
	} {
		data, err := dist.ReadFile(f.src)
		if err != nil {
			return err
		}
		files = append(files, installFile{f.dst, data})
	}
	for _, f := range files {
		if err := writeFile(f.path, f.data, 0o644); err != nil {
			return err
		}
		fmt.Println("installed", f.path)
	}
	fmt.Println("installed", installBinary)
	if err := reloadBus(); err != nil {
		return err
	}
	return stopRunning()
}

// uninstall removes what install added.
func uninstall() error {
	if os.Geteuid() != 0 {
		return errors.New("uninstall must run as root")
	}
	var errs []error
	for _, p := range []string{installService, installConf, installPolicy, installBinary} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		} else if err == nil {
			fmt.Println("removed", p)
		}
	}
	return errors.Join(append(errs, reloadBus(), stopRunning())...)
}

// stopRunning ends a helper that is still running the previous binary; D-Bus starts the new one on the next call.
func stopRunning() error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	var pid uint32
	if err := conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, busName).Store(&pid); err != nil {
		return nil
	}
	if p, err := os.FindProcess(int(pid)); err == nil {
		if err := p.Signal(syscall.SIGTERM); err != nil {
			return err
		}
		fmt.Println("stopped the running helper")
	}
	return nil
}

func reloadBus() error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.BusObject().Call("org.freedesktop.DBus.ReloadConfig", 0).Err
}
