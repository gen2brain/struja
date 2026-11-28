package main

import (
	"github.com/godbus/dbus/v5"
)

type authority interface {
	check(sender, action string) (authorized, challenge bool, err error)
}

type polkitAuthority struct {
	conn *dbus.Conn
}

type polkitSubject struct {
	Kind    string
	Details map[string]dbus.Variant
}

type polkitResult struct {
	Authorized bool
	Challenge  bool
	Details    map[string]string
}

const allowUserInteraction = 1

// check asks polkit whether the bus client sender may perform action, letting it ask for a password.
func (p polkitAuthority) check(sender, action string) (authorized, challenge bool, err error) {
	subject := polkitSubject{Kind: "system-bus-name", Details: map[string]dbus.Variant{"name": dbus.MakeVariant(sender)}}
	var result polkitResult
	err = p.conn.Object("org.freedesktop.PolicyKit1", "/org/freedesktop/PolicyKit1/Authority").
		Call("org.freedesktop.PolicyKit1.Authority.CheckAuthorization", 0, subject, action, map[string]string{}, uint32(allowUserInteraction), "").
		Store(&result)
	if err != nil {
		return false, false, err
	}
	return result.Authorized, result.Challenge, nil
}
