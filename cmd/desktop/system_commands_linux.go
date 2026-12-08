package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	shortcutPortal     = "org.freedesktop.portal.Desktop"
	shortcutPortalPath = "/org/freedesktop/portal/desktop"
	shortcutAPI        = "org.freedesktop.portal.GlobalShortcuts"
	requestAPI         = "org.freedesktop.portal.Request"
	shortcutAppID      = "dev.xfolder.Desktop"
)

var linuxShortcutBus *dbus.Conn

type portalShortcut struct {
	ID         string
	Properties map[string]dbus.Variant
}

func registerNativeBindings(bindings []systemBinding) error {
	if linuxShortcutBus != nil {
		_ = linuxShortcutBus.Close()
		linuxShortcutBus = nil
	}
	if len(bindings) == 0 {
		return nil
	}
	keys := make([]portalShortcut, 0, len(bindings))
	commands := make(map[string]string, len(bindings))
	for _, binding := range bindings {
		trigger, err := portalTrigger(binding.shortcut)
		if err != nil {
			return err
		}
		// The portal remembers each binding by ID across sessions and preference edits.
		digest := sha256.Sum256([]byte(binding.id + "\x00" + trigger))
		id := fmt.Sprintf("xfolder-%x", digest[:16])
		if _, exists := commands[id]; exists {
			return errors.New("duplicate Linux global shortcut")
		}
		keys = append(keys, portalShortcut{id, map[string]dbus.Variant{
			"description": dbus.MakeVariant(strings.TrimPrefix(binding.id, "launch:")), "preferred_trigger": dbus.MakeVariant(trigger),
		}})
		commands[id] = binding.id
	}
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("connect to the Linux desktop portal: %w", err)
	}
	keep := false
	defer func() {
		if !keep {
			_ = bus.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// Newer portals require an app ID. Older portals and sandboxes can identify
	// the caller themselves, so still try CreateSession if Register fails.
	registry := bus.Object(shortcutPortal, shortcutPortalPath)
	identityErr := registry.CallWithContext(ctx, "org.freedesktop.host.portal.Registry.Register", 0,
		shortcutAppID, map[string]dbus.Variant{}).Err
	response, err := shortcutRequest(ctx, bus, "CreateSession", nil, map[string]dbus.Variant{
		"session_handle_token": dbus.MakeVariant("s" + rand.Text()),
	})
	if err != nil {
		if identityErr != nil {
			return errors.Join(err, fmt.Errorf("identify XFolder to the Linux desktop portal: %w", identityErr))
		}
		return err
	}
	var session dbus.ObjectPath
	switch value := response["session_handle"].Value().(type) {
	case string:
		session = dbus.ObjectPath(value)
	case dbus.ObjectPath:
		session = value
	}
	if !session.IsValid() || !strings.HasPrefix(string(session), "/org/freedesktop/portal/desktop/session/") {
		return errors.New("the Linux desktop portal returned an invalid shortcut session")
	}
	activation := make(chan *dbus.Signal, 32)
	bus.Signal(activation)
	if err := bus.AddMatchSignalContext(ctx, dbus.WithMatchSender(shortcutPortal), dbus.WithMatchInterface(shortcutAPI),
		dbus.WithMatchMember("Activated"), dbus.WithMatchArgPath(0, string(session))); err != nil {
		return err
	}
	response, err = shortcutRequest(ctx, bus, "BindShortcuts", []any{session, keys, ""}, nil)
	if err != nil {
		return err
	}
	var accepted []portalShortcut
	if err := dbus.Store([]any{response["shortcuts"].Value()}, &accepted); err != nil || len(accepted) != len(keys) {
		return errors.New("the Linux desktop portal did not register all requested shortcuts")
	}
	registered := make(map[string]bool, len(accepted))
	for _, key := range accepted {
		if commands[key.ID] == "" || registered[key.ID] {
			return errors.New("the Linux desktop portal returned unexpected shortcuts")
		}
		// Some portals keep declined shortcuts by ID with no active trigger.
		if value, present := key.Properties["trigger_description"]; present {
			trigger, valid := value.Value().(string)
			if !valid || strings.TrimSpace(trigger) == "" {
				return fmt.Errorf("the Linux desktop portal left %q without an active shortcut", commands[key.ID])
			}
		}
		registered[key.ID] = true
	}
	linuxShortcutBus, keep = bus, true
	go func() {
		for {
			select {
			case <-bus.Context().Done():
				return
			case signal, ok := <-activation:
				if !ok {
					return
				}
				if signal.Name == shortcutAPI+".Activated" && len(signal.Body) >= 2 && signal.Body[0] == session {
					if key, ok := signal.Body[1].(string); ok && commands[key] != "" {
						emitNativeCommand(commands[key])
					}
				}
			}
		}
	}()
	return nil
}

func shortcutRequest(ctx context.Context, bus *dbus.Conn, method string, args []any, options map[string]dbus.Variant) (map[string]dbus.Variant, error) {
	if options == nil {
		options = make(map[string]dbus.Variant)
	}
	token := "r" + rand.Text()
	options["handle_token"] = dbus.MakeVariant(token)
	sender := strings.ReplaceAll(strings.TrimPrefix(bus.Names()[0], ":"), ".", "_")
	request := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + token)
	filter := []dbus.MatchOption{dbus.WithMatchSender(shortcutPortal), dbus.WithMatchInterface(requestAPI),
		dbus.WithMatchMember("Response"), dbus.WithMatchObjectPath(request)}
	signals := make(chan *dbus.Signal, 8)
	bus.Signal(signals)
	defer bus.RemoveSignal(signals)
	if err := bus.AddMatchSignalContext(ctx, filter...); err != nil {
		return nil, err
	}
	defer bus.RemoveMatchSignalContext(ctx, filter...)
	var actual dbus.ObjectPath
	portal := bus.Object(shortcutPortal, shortcutPortalPath)
	if err := portal.CallWithContext(ctx, shortcutAPI+"."+method, 0, append(args, options)...).Store(&actual); err != nil {
		return nil, fmt.Errorf("Linux desktop shortcut portal %s: %w", method, err)
	}
	if actual != request {
		return nil, errors.New("the Linux desktop portal did not honor the request token")
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case signal, ok := <-signals:
			if !ok {
				return nil, errors.New("the Linux shortcut portal disconnected")
			}
			if signal.Name != requestAPI+".Response" || signal.Path != request {
				continue
			}
			var result uint32
			var data map[string]dbus.Variant
			if err := dbus.Store(signal.Body, &result, &data); err != nil {
				return nil, err
			}
			if result != 0 {
				return nil, errors.New("the Linux desktop denied or canceled shortcut registration")
			}
			return data, nil
		}
	}
}

func portalTrigger(shortcut string) (string, error) {
	parts := strings.Split(shortcut, "+")
	modifiers := map[string]string{"Ctrl": "CTRL", "Alt": "ALT", "Shift": "SHIFT", "Meta": "LOGO"}
	for i := range parts[:len(parts)-1] {
		value := modifiers[parts[i]]
		if value == "" {
			return "", fmt.Errorf("invalid Linux shortcut modifier %q", parts[i])
		}
		parts[i] = value
	}
	key := strings.TrimPrefix(strings.TrimPrefix(parts[len(parts)-1], "Key"), "Digit")
	if mapped := map[string]string{"ArrowUp": "Up", "ArrowDown": "Down", "ArrowLeft": "Left",
		"ArrowRight": "Right", "Space": "space", "Period": "period"}[key]; mapped != "" {
		key = mapped
	}
	if key == "" || len(parts) < 2 {
		return "", fmt.Errorf("invalid Linux shortcut %q", shortcut)
	}
	parts[len(parts)-1] = key
	return strings.Join(parts, "+"), nil
}

func setNativeMenuBar(bool, string) {}
