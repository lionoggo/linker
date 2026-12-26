package helper

import (
	"errors"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/node"
	"math"
	"strings"
)

// Reviewed against sing-box v1.14.6 and Linker's compiler. This is an explicit
// configuration capability boundary, not a mirror of all upstream options.
// Unknown fields/types fail before any input is opened. Extend it only after
// reviewing the new option's consumers, including indirect filesystem access.
const helperConfigVersion = "v1.14.6"

type configShape struct {
	fields          map[string]*configShape
	item            *configShape
	variants        map[string]*configShape
	data            bool
	stringShorthand bool
}

func configObject(leaves string, children map[string]*configShape) *configShape {
	fields := make(map[string]*configShape)
	for _, key := range strings.Fields(leaves) {
		fields[key] = configLeaf
	}
	for key, child := range children {
		fields[key] = child
	}
	return &configShape{fields: fields}
}

var configLeaf = &configShape{}

func configList(item *configShape) *configShape { return &configShape{item: item} }
func configVariants(variants map[string]*configShape) *configShape {
	return &configShape{variants: variants}
}

func (s *configShape) check(value any, depth int) error {
	if depth > 64 {
		return errors.New("helper: config nesting exceeds policy limit")
	}
	if s.stringShorthand {
		if _, ok := value.(string); ok {
			return nil
		}
	}
	if s.item != nil {
		items, ok := value.([]any)
		if !ok {
			return errors.New("helper: expected config array")
		}
		for _, item := range items {
			if err := s.item.check(item, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if s.fields != nil || s.variants != nil || s.data {
		obj, ok := value.(map[string]any)
		if !ok || obj == nil {
			return errors.New("helper: expected config object")
		}
		if s.variants != nil {
			typ, _ := obj["type"].(string)
			selected := s.variants[typ]
			if selected == nil {
				return errors.New("helper: unsupported config type")
			}
			return selected.check(value, depth+1)
		}
		for key, v := range obj {
			child := s.fields[key]
			if s.data {
				child = configLeaf
			}
			if child == nil {
				return errors.New("helper: unsupported config field")
			}
			if err := child.check(v, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	// Leaf/listable data cannot smuggle another options object. sing-box still
	// validates the exact scalar types and semantic ranges after this policy.
	switch v := value.(type) {
	case string, bool, float64:
		return nil
	case []any:
		for _, item := range v {
			switch item.(type) {
			case string, bool, float64:
			default:
				return errors.New("helper: invalid config data list")
			}
		}
		return nil
	default:
		return errors.New("helper: invalid config scalar")
	}
}

func helperConfigShape() *configShape {
	tls := configObject("enabled server_name insecure alpn min_version max_version cipher_suites certificate certificate_path client_certificate client_certificate_path client_key client_key_path key key_path", map[string]*configShape{
		"utls":    configObject("enabled fingerprint", nil),
		"reality": configObject("enabled public_key short_id", nil),
		"ech":     configObject("enabled config config_path key key_path query_server_name", nil),
	})
	headers := &configShape{data: true}
	transport := configVariants(map[string]*configShape{
		"ws":          configObject("type path max_early_data early_data_header_name", map[string]*configShape{"headers": headers}),
		"http":        configObject("type host path", map[string]*configShape{"headers": headers}),
		"httpupgrade": configObject("type host path", map[string]*configShape{"headers": headers}),
		"grpc":        configObject("type service_name", nil),
	})
	// XHTTP (core.TypeXHTTP): settings Xray reads as numbers, ranges,
	// strings or booleans; the compiler passes on no others
	// (node.XHTTPExtraKeys). Nothing here names a file or a program.
	xhttpExtra := configObject(strings.Join(node.XHTTPExtraKeys, " "), map[string]*configShape{
		"xmux": configObject(strings.Join(node.XHTTPXMUXKeys, " "), nil),
	})
	xhttpTransport := configVariants(map[string]*configShape{
		"xhttp": configObject("type host path mode", map[string]*configShape{"headers": headers, "extra": xhttpExtra}),
	})
	outbound := func(fields string) *configShape {
		return configObject("type tag server server_port detour domain_resolver inet4_bind_address inet6_bind_address "+fields, map[string]*configShape{"tls": tls, "transport": transport})
	}
	outbounds := map[string]*configShape{
		"direct": configObject("type tag detour", nil), "block": configObject("type tag", nil), "dns": configObject("type tag", nil),
		// This adapter can only select a built-in resolver mode. It has no
		// configurable dialer, executable, or file input.
		core.TypeTailscaleDirect: configObject("type tag resolve", nil),
		"socks":                  outbound("version username password"), "http": outbound("username password"),
		"shadowsocks": outbound("method password plugin plugin_opts udp_over_tcp"),
		"shadowtls":   outbound("version password"),
		"vmess":       outbound("uuid security alter_id packet_encoding global_padding authenticated_length"),
		"vless":       outbound("uuid flow packet_encoding"), "trojan": outbound("password"),
		"hysteria":  outbound("auth_str up_mbps down_mbps obfs server_ports hop_interval"),
		"hysteria2": outbound("password up_mbps down_mbps server_ports hop_interval"),
		"tuic":      outbound("uuid password congestion_control udp_relay_mode zero_rtt_handshake heartbeat"),
		"anytls":    outbound("password idle_session_check_interval idle_session_timeout min_idle_session"),
		"ssh":       outbound("user password private_key private_key_path private_key_passphrase host_key host_key_algorithms"),
		"snell":     outbound("psk version obfs_mode obfs_host"),
	}
	outbounds[core.TypeAnyTLS] = outbound("password idle_session_check_interval idle_session_timeout min_idle_session certificate_sha256")
	outbounds["hysteria2"].fields["obfs"] = configObject("type password", nil)
	outbounds[core.TypeXHTTP] = outbound("uuid")
	outbounds[core.TypeXHTTP].fields["transport"] = xhttpTransport
	for _, typ := range strings.Fields("selector urltest linker-fallback linker-load-balance linker-smart") {
		outbounds[typ] = configObject("type tag outbounds default url interval idle_timeout tolerance timeout strategy interrupt_exist_connections", nil)
	}
	outbounds["linker-fallback"].fields["interrupt_dns_connections"] = configLeaf
	inbound := configVariants(map[string]*configShape{
		// The isolated Linux TUN acceptance server also uses this basic inbound.
		"shadowsocks": configObject("type tag listen listen_port method password", nil),
		"mixed":       configObject("type tag listen listen_port set_system_proxy", map[string]*configShape{"users": configList(configObject("username password", nil))}),
		// Listeners: SOCKS- and HTTP-only ports may ask for a password too.
		"socks":  configObject("type tag listen listen_port", map[string]*configShape{"users": configList(configObject("username password", nil))}),
		"http":   configObject("type tag listen listen_port", map[string]*configShape{"users": configList(configObject("username password", nil))}),
		"direct": configObject("type tag listen listen_port network", nil),
		"tun":    configObject("type tag interface_name address mtu auto_route strict_route stack route_address route_exclude_address auto_redirect include_interface exclude_interface include_package exclude_package iproute2_table_index iproute2_rule_index", nil),
	})
	// Rules have recursive logical conditions; no arbitrary options object is a
	// leaf, even when it occurs in an array or a future rule action.
	rule := configObject("type mode invert inbound ip_version network protocol domain domain_suffix domain_keyword domain_regex ip_cidr ip_is_private source_ip_cidr source_ip_is_private source_mac_address port port_range source_port source_port_range process_name process_path process_path_regex package_name auth_user rule_set rule_set_ip_cidr_match_source preferred_by action outbound override_address override_port server strategy query_type rewrite_ttl answer authority additional rcode match_response disable_cache disable_optimistic_cache", nil)
	rule.fields["rules"] = configList(rule)
	ruleSets := configVariants(map[string]*configShape{
		"":       configObject("type tag rules", map[string]*configShape{"rules": configList(rule)}),
		"inline": configObject("type tag rules", map[string]*configShape{"rules": configList(rule)}),
		"local":  configObject("type tag format path", nil),
		"remote": configObject("type tag format url download_detour update_interval initial_path", nil),
	})
	resolver := configObject("server strategy disable_cache disable_optimistic_cache", nil)
	dnsResolver := *resolver
	dnsResolver.stringShorthand = true
	// The custom transport accepts only UDP/TCP Quad100 in its constructor.
	// Unlike the general DNS dialers, it takes no detour or other dialer options.
	dnsServers := map[string]*configShape{
		core.TypeTailscaleDNS: configObject("type tag server server_port network", nil),
		// The embedded tailnet's MagicDNS: answered by its endpoint.
		"tailscale": configObject("type tag endpoint accept_default_resolvers accept_search_domain", nil),
		// Only tags of other DNS servers in the same config, and a delay:
		// it dials nothing itself.
		core.TypeDNSFallback: configObject("type tag servers delay", nil),
		// The hosts file, the system's per-domain resolvers, then another
		// server of the same config.
		core.TypeDNSSystem: configObject("type tag upstream", nil),
	}
	for _, typ := range strings.Fields("udp tcp tls https quic h3 local dhcp fakeip") {
		dnsServers[typ] = configObject("type tag server server_port path detour inet4_range inet6_range interface", map[string]*configShape{"tls": tls, "domain_resolver": &dnsResolver})
	}
	return configObject("$schema", map[string]*configShape{
		"log":         configObject("disabled level output timestamp", nil),
		"certificate": configObject("store certificate certificate_path", nil),
		"dns":         configObject("final strategy independent_cache reverse_mapping cache_capacity disable_cache disable_expire", map[string]*configShape{"servers": configList(configVariants(dnsServers)), "rules": configList(rule)}),
		"inbounds":    configList(inbound), "outbounds": configList(configVariants(outbounds)),
		"endpoints": configList(configVariants(map[string]*configShape{
			// The embedded tailnet: exactly what Linker's compiler emits. No
			// SSH server, certificates, DERP or relay server, system
			// interface or dialer; both folders are replaced by the
			// Helper's own (tailnetDirs).
			"tailscale": configObject("type tag state_directory taildrop_directory auth_key control_url hostname ephemeral accept_routes exit_node exit_node_allow_lan_access advertise_routes advertise_exit_node advertise_tags", nil),
			"wireguard": configObject("type tag address private_key mtu detour inet4_bind_address inet6_bind_address", map[string]*configShape{"peers": configList(configObject("address port public_key pre_shared_key allowed_ips reserved", nil))}),
			// AmneziaWG: WireGuard's options (no reserved bytes) and its own.
			core.TypeAmneziaWG: configObject("type tag address private_key mtu detour inet4_bind_address inet6_bind_address", map[string]*configShape{
				"peers": configList(configObject("address port public_key pre_shared_key allowed_ips persistent_keepalive_interval", nil)),
				"amnezia": configObject("jc jmin jmax s1 s2 s3 s4 h1 h2 h3 h4 i1 i2 i3 i4 i5 header_protection_key content_padding_addition "+
					"rekey_after_time rekey_timeout reject_after_time keepalive_timeout max_handshake_attempts random_trailers disable_cookies", nil),
			}),
		})),
		"route":        configObject("final auto_detect_interface find_process find_neighbor", map[string]*configShape{"default_domain_resolver": resolver, "rules": configList(rule), "rule_set": configList(ruleSets)}),
		"experimental": configObject("", map[string]*configShape{"cache_file": configObject("enabled path store_fakeip", nil), "clash_api": configObject("external_controller secret external_ui external_ui_download_url external_ui_download_detour", nil)}),
	})
}

var helperConfigPolicy = helperConfigShape()

func validateHelperConfig(cfg map[string]any) error {
	if raw, ok := cfg[core.KeyLimits]; ok {
		if err := validateLimits(raw, cfg); err != nil {
			return err
		}
		rest := make(map[string]any, len(cfg))
		for k, v := range cfg {
			if k != core.KeyLimits {
				rest[k] = v
			}
		}
		cfg = rest
	}
	if err := helperConfigPolicy.check(cfg, 0); err != nil {
		return err
	}
	// A line on the tailnet binds the unspecified address, which only turns
	// the default interface binding off (V2EX #247); no other local address.
	for _, raw := range []string{"outbounds", "endpoints"} {
		items, _ := cfg[raw].([]any)
		for _, item := range items {
			obj := item.(map[string]any)
			for key, want := range map[string]string{"inet4_bind_address": "0.0.0.0", "inet6_bind_address": "::"} {
				if v, ok := obj[key]; ok && v != want {
					return errors.New("helper: only the unspecified bind address is allowed")
				}
			}
		}
	}
	// These options are not pure JSON: plugin strings have their own parser,
	// and a core-managed system proxy would mutate the service account's HKCU.
	for _, raw := range []string{"inbounds", "outbounds"} {
		items, _ := cfg[raw].([]any)
		for _, item := range items {
			obj := item.(map[string]any)
			if v, ok := obj["set_system_proxy"]; ok && v != false {
				return errors.New("helper: core-managed system proxy is forbidden")
			}
			plugin, _ := obj["plugin"].(string)
			if p, ok := obj["plugin"]; ok {
				if _, ok := p.(string); !ok {
					return errors.New("helper: invalid plugin")
				}
			}
			opts, _ := obj["plugin_opts"].(string)
			if p, ok := obj["plugin_opts"]; ok {
				if _, ok := p.(string); !ok {
					return errors.New("helper: invalid plugin options")
				}
			}
			if err := validatePluginOptions(plugin, opts); err != nil {
				return err
			}
		}
	}
	return nil
}

// Decode SIP003 option boundaries before applying the builtin-plugin key
// allowlist. Escaped semicolons/equals are data; escaped key bytes still form
// the same key. Values (including inline certRaw) are never logged.
func validatePluginOptions(plugin, text string) error {
	if len(text) > 64<<10 {
		return errors.New("helper: plugin options exceed the size limit")
	}
	allowed := ""
	switch plugin {
	case "v2ray-plugin":
		allowed = "tls certRaw mode host path mux"
	case "obfs-local":
		allowed = "obfs obfs-host"
	case "":
		if text == "" {
			return nil
		}
		return errors.New("helper: plugin options require a supported plugin")
	default:
		return errors.New("helper: unsupported plugin")
	}
	allowedKeys := make(map[string]bool)
	for _, key := range strings.Fields(allowed) {
		allowedKeys[key] = true
	}
	for len(text) > 0 {
		var key strings.Builder
		inValue := false
		for len(text) > 0 {
			ch := text[0]
			text = text[1:]
			if ch == '\\' {
				if len(text) == 0 {
					return errors.New("helper: incomplete plugin option escape")
				}
				ch = text[0]
				text = text[1:]
			} else if ch == ';' {
				break
			} else if ch == '=' && !inValue {
				inValue = true
				continue
			}
			if !inValue {
				key.WriteByte(ch)
			}
		}
		if key.Len() == 0 || !allowedKeys[key.String()] {
			return errors.New("helper: unsupported plugin option (file options are not permitted)")
		}
	}
	return nil
}

// validateLimits checks listeners' speed limits (core.KeyLimits): each
// names a listener inbound of this config, with down and up (bytes per
// second) as whole numbers from 1 to core.MaxLimit, and nothing else.
func validateLimits(raw any, cfg map[string]any) error {
	limits, ok := raw.(map[string]any)
	if !ok {
		return errors.New("helper: invalid speed limits")
	}
	inbounds := map[string]bool{}
	items, _ := cfg["inbounds"].([]any)
	for _, item := range items {
		if obj, ok := item.(map[string]any); ok {
			if tag, ok := obj["tag"].(string); ok && strings.HasPrefix(tag, core.ListenerTagPrefix) {
				inbounds[tag] = true
			}
		}
	}
	for tag, v := range limits {
		if !inbounds[tag] {
			return errors.New("helper: speed limit for an unknown listener")
		}
		lim, ok := v.(map[string]any)
		if !ok || len(lim) == 0 {
			return errors.New("helper: invalid speed limit")
		}
		for key, rate := range lim {
			n, ok := rate.(float64)
			if (key != "down" && key != "up") || !ok || n != math.Trunc(n) || n < 1 || n > core.MaxLimit {
				return errors.New("helper: invalid speed limit")
			}
		}
	}
	return nil
}
