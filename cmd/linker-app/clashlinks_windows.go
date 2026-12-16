package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"golang.org/x/sys/windows/registry"
)

const (
	clashKey = `Software\Classes\clash`
	// A handler chosen in Settings › Default apps: Windows uses it before
	// HKCU\Software\Classes, and an app cannot set it.
	clashUserChoice = `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\clash\UserChoice`
)

// clashSystem is clash:// in the current user's registry. Snapshots are
// the whole key tree (description, icon, every verb), so what another
// client registered comes back exactly.
type clashSystem struct{}

func (clashSystem) Supported() bool { return true }

func (clashSystem) ID() string {
	exe, _ := os.Executable()
	return `"` + exe + `" "%1"`
}

func (clashSystem) Current() (string, error) {
	if k, err := registry.OpenKey(registry.CURRENT_USER, clashUserChoice, registry.QUERY_VALUE); err == nil {
		prog, _, _ := k.GetStringValue("ProgId")
		k.Close()
		if prog != "" {
			return "userchoice:" + prog, nil
		}
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, clashKey+`\shell\open\command`, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer k.Close()
	cmd, _, err := k.GetStringValue("")
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return cmd, err
}

func (clashSystem) Snapshot() (string, error) {
	tree, err := exportKey(clashKey)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(tree)
	return string(b), err
}

func (s clashSystem) TakeOver() error {
	if cur, _ := s.Current(); strings.HasPrefix(cur, "userchoice:") {
		return errors.New("Windows sends clash:// links to the app chosen in Settings › Default apps; choose Linker there")
	}
	snap, err := s.Snapshot()
	if err != nil {
		return err
	}
	if err := deleteTree(clashKey); err != nil {
		return err
	}
	exe, _ := os.Executable()
	err = importKey(clashKey, regKey{
		Values: []regValue{sz("", "URL:Linker"), sz("URL Protocol", "")},
		Keys: map[string]regKey{
			"DefaultIcon": {Values: []regValue{sz("", `"`+exe+`",0`)}},
			"shell":       {Keys: map[string]regKey{"open": {Keys: map[string]regKey{"command": {Values: []regValue{sz("", s.ID())}}}}}},
		},
	})
	if err != nil {
		// Half written: put back what was there, so a refusal changes nothing.
		_ = s.Restore(snap)
	}
	return err
}

func (clashSystem) Restore(snapshot string) error {
	if err := deleteTree(clashKey); err != nil {
		return err
	}
	if snapshot == "" {
		return nil // nothing per-user before: a machine-wide handler applies again
	}
	var tree regKey
	if err := json.Unmarshal([]byte(snapshot), &tree); err != nil {
		return err
	}
	return importKey(clashKey, tree)
}

// regKey and regValue are a registry key tree as saved in a snapshot:
// each value's type and raw bytes, so every type (REG_NONE, big-endian
// DWORD, links, ...) comes back as it was.
type regKey struct {
	Values []regValue        `json:"values,omitempty"`
	Keys   map[string]regKey `json:"keys,omitempty"`
}

type regValue struct {
	Name string `json:"name"`
	Type uint32 `json:"type"`
	Data []byte `json:"data,omitempty"`
}

// sz is a REG_SZ value.
func sz(name, s string) regValue {
	u := utf16.Encode([]rune(s + "\x00"))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		b[2*i], b[2*i+1] = byte(c), byte(c>>8)
	}
	return regValue{Name: name, Type: registry.SZ, Data: b}
}

func exportKey(path string) (regKey, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return regKey{}, err
	}
	defer k.Close()
	var out regKey
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return regKey{}, err
	}
	for _, n := range names {
		size, _, err := k.GetValue(n, nil)
		if err != nil && !errors.Is(err, registry.ErrShortBuffer) {
			return regKey{}, err
		}
		buf := make([]byte, size)
		size, typ, err := k.GetValue(n, buf)
		if err != nil {
			return regKey{}, err
		}
		out.Values = append(out.Values, regValue{Name: n, Type: typ, Data: buf[:size]})
	}
	subs, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return regKey{}, err
	}
	for _, s := range subs {
		sub, err := exportKey(path + `\` + s)
		if err != nil {
			return regKey{}, err
		}
		if out.Keys == nil {
			out.Keys = map[string]regKey{}
		}
		out.Keys[s] = sub
	}
	return out, nil
}

var procRegSetValueExW = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegSetValueExW")

// setRaw writes a value with its type and bytes as they are (the registry
// package only writes the types it knows).
func setRaw(k registry.Key, v regValue) error {
	name, err := windows.UTF16PtrFromString(v.Name)
	if err != nil {
		return err
	}
	var data *byte
	if len(v.Data) > 0 {
		data = &v.Data[0]
	}
	r, _, _ := procRegSetValueExW.Call(uintptr(k), uintptr(unsafe.Pointer(name)), 0, uintptr(v.Type), uintptr(unsafe.Pointer(data)), uintptr(len(v.Data)))
	if r != 0 {
		return windows.Errno(r)
	}
	return nil
}

func importKey(path string, t regKey) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	for _, v := range t.Values {
		if err := setRaw(k, v); err != nil {
			k.Close()
			return err
		}
	}
	k.Close()
	for name, sub := range t.Keys {
		if err := importKey(path+`\`+name, sub); err != nil {
			return err
		}
	}
	return nil
}

// deleteTree removes a key and everything under it (DeleteKey removes only
// keys without subkeys).
func deleteTree(path string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	subs, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return err
	}
	for _, s := range subs {
		if err := deleteTree(path + `\` + s); err != nil {
			return err
		}
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
