package sysproxy

import (
	"fmt"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const internetSettings = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

var (
	wininet               = syscall.NewLazyDLL("wininet.dll")
	procInternetSetOption = wininet.NewProc("InternetSetOptionW")
)

const (
	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37
)

// notify tells WinINet-based apps (and browsers that follow it) to re-read settings.
func notify() {
	_, _, _ = procInternetSetOption.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOption.Call(0, internetOptionRefresh, 0, 0)
}

func open() (registry.Key, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettings, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return 0, fmt.Errorf("open internet settings: %w", err)
	}
	return k, nil
}

func enable(host string, port int) error {
	k, err := open()
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("ProxyServer", fmt.Sprintf("%s:%d", host, port)); err != nil {
		return err
	}
	if err := k.SetStringValue("ProxyOverride", strings.Join(Bypass, ";")); err != nil {
		return err
	}
	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return err
	}
	notify()
	return nil
}

func disable() error {
	k, err := open()
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetDWordValue("ProxyEnable", 0); err != nil {
		return err
	}
	notify()
	return nil
}

func get() (Status, error) {
	k, err := open()
	if err != nil {
		return Status{}, err
	}
	defer k.Close()
	en, _, _ := k.GetIntegerValue("ProxyEnable")
	server, _, _ := k.GetStringValue("ProxyServer")
	return Status{Enabled: en == 1, Server: server}, nil
}

// effective reads the WinINet settings apps use (the same key Linker
// writes), PAC included.
func effective() (Proxies, error) {
	k, err := open()
	if err != nil {
		return Proxies{}, err
	}
	defer k.Close()
	en, _, _ := k.GetIntegerValue("ProxyEnable")
	server, _, _ := k.GetStringValue("ProxyServer")
	pac, _, _ := k.GetStringValue("AutoConfigURL")
	return parseWinINet(en == 1, server, pac), nil
}
