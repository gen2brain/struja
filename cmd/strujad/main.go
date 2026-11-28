// Command strujad is the struja root helper, a D-Bus system service authorized through polkit.
package main

import (
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	busName  = "io.github.gen2brain.struja.Helper1"
	objPath  = dbus.ObjectPath("/io/github/gen2brain/struja/Helper1")
	iface    = busName
	idleTime = time.Minute
)

var appVersion string

func version() string {
	if appVersion != "" {
		return appVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		v := info.Main.Version
		for _, kv := range info.Settings {
			if kv.Key == "vcs.revision" && kv.Value != "" {
				v = kv.Value[:min(len(kv.Value), 7)]
			}
		}
		return v
	}
	return ""
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("strujad: ")
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "install":
			err = install()
		case "uninstall":
			err = uninstall()
		case "version":
			fmt.Println("strujad", version())
		default:
			fmt.Fprintln(os.Stderr, "Usage: strujad [install | uninstall | version]")
			os.Exit(1)
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}

	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		log.Fatal(err)
	}
	h := newHelper(conn, "/", polkitAuthority{conn})
	if err := h.serve(); err != nil {
		log.Fatal(err)
	}
	h.waitIdle(idleTime)
}

type helper struct {
	conn      *dbus.Conn
	root      string
	authority authority
	last      atomic.Int64
}

func newHelper(conn *dbus.Conn, root string, a authority) *helper {
	h := &helper{conn: conn, root: root, authority: a}
	h.touch()
	return h
}

func (h *helper) touch() {
	h.last.Store(time.Now().UnixNano())
}

func (h *helper) serve() error {
	if err := h.conn.Export(h, objPath, iface); err != nil {
		return err
	}
	if err := h.conn.Export(introspectable(introspectXML), objPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}
	reply, err := h.conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("%s is already owned", busName)
	}
	return nil
}

// waitIdle returns once no method was called for d, after giving up the bus name.
func (h *helper) waitIdle(d time.Duration) {
	for {
		idle := time.Since(time.Unix(0, h.last.Load()))
		if idle >= d {
			h.conn.ReleaseName(busName)
			return
		}
		time.Sleep(d - idle)
	}
}

type introspectable string

func (i introspectable) Introspect() (string, *dbus.Error) {
	return string(i), nil
}

const introspectXML = `<node>
  <interface name="io.github.gen2brain.struja.Helper1">
    <method name="Version"><arg type="s" direction="out"/></method>
    <method name="Energy"><arg type="a(stt)" direction="out"/></method>
    <method name="SetChargeThresholds"><arg name="battery" type="s" direction="in"/><arg name="start" type="u" direction="in"/><arg name="end" type="u" direction="in"/></method>
    <method name="SetTurbo"><arg name="on" type="b" direction="in"/></method>
    <method name="SetFrequencyLimits"><arg name="min_mhz" type="u" direction="in"/><arg name="max_mhz" type="u" direction="in"/></method>
    <method name="SetFanLevel"><arg name="level" type="s" direction="in"/></method>
  </interface>
  <interface name="org.freedesktop.DBus.Introspectable">
    <method name="Introspect"><arg type="s" direction="out"/></method>
  </interface>
</node>`
