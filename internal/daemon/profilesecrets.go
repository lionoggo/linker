package daemon

import (
	"net/url"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

// secretPlaceholder stands for a secret in a profile shown without secrets
// (GET /v1/profile). Saving puts the original back by node name.
const secretPlaceholder = "***"

// maskedProfile is a copy of p with node secrets and subscription URLs
// replaced by placeholders: structured fields by ***, share links by the
// link with its credentials as *** (the whole link when they cannot be
// cut out), subscription URLs by MaskURL.
func maskedProfile(p *profile.Profile) *profile.Profile {
	m := p.Clone()
	for i, e := range m.Proxies {
		if e.URI != "" {
			m.Proxies[i].URI = maskURI(e.URI)
			continue
		}
		m.Proxies[i].Node = e.Node.Redacted()
	}
	for i := range m.Subscriptions {
		m.Subscriptions[i].URL = MaskURL(m.Subscriptions[i].URL)
	}
	maskDNSResolverURLs(m.DNS.Servers)
	// Nodes an override adds carry secrets like any other; header values
	// in its patches may too.
	for i := range m.Overrides {
		maskOverride(&m.Overrides[i])
	}
	maskListeners(m.Listeners)
	if a := m.LANAuth; a != nil && a.Password != "" {
		a.Password = secretPlaceholder
	}
	return m
}

func maskDNSResolverURLs(servers []profile.DNSServer) {
	for i := range servers {
		servers[i].URL = maskDNSResolverURL(servers[i].URL, servers[i].Via)
	}
}

func maskDNSResolverURL(raw, via string) string {
	u, err := profile.ParseDNSResolverURL(raw, via)
	if err != nil {
		return "…"
	}
	if u.Path != "" {
		// DoH "/" is not the default "/dns-query".
		return MaskURL(raw)
	}
	return raw
}

// A hidden DNS URL is reusable only for the same resolver and via.
// Changing where the request goes requires re-entering the full URL.
func mergeDNSResolverURLs(p, cur *profile.Profile) error {
	for i, s := range p.DNS.Servers {
		u, err := url.Parse(s.URL)
		if err != nil || u.Path != "/…" {
			continue
		}
		if old, ok := cur.DNS.Resolver(s.Name); ok && s.Via == old.Via && s.URL == maskDNSResolverURL(old.URL, old.Via) {
			p.DNS.Servers[i].URL = old.URL
		} else {
			return placeholderErr(s.Name, "a new, renamed or retargeted DNS resolver needs its full URL")
		}
	}
	return nil
}

// mergeLANSecret puts the saved LAN password back where p has the
// placeholder, for the same username.
func mergeLANSecret(p, cur *profile.Profile) error {
	a := p.LANAuth
	if a == nil || a.Password != secretPlaceholder {
		return nil
	}
	if c := cur.LANAuth; c != nil && c.Username == a.Username && c.Password != "" {
		a.Password = c.Password
		return nil
	}
	return placeholderErr("lan_auth", "a new username needs its password again")
}

// maskListeners replaces listeners' passwords with ***.
func maskListeners(ls []profile.Listener) {
	for i := range ls {
		users := append([]profile.ListenerUser(nil), ls[i].Users...)
		for j := range users {
			users[j].Password = secretPlaceholder
		}
		ls[i].Users = users
	}
}

// mergeListenerSecrets puts saved listener passwords back where ls has
// placeholders: by listener name and username, from cur. A placeholder
// with no such password is an error.
func mergeListenerSecrets(ls, cur []profile.Listener) error {
	saved := map[[2]string]string{}
	for _, l := range cur {
		for _, u := range l.Users {
			saved[[2]string{l.Name, u.Username}] = u.Password
		}
	}
	for i, l := range ls {
		for j, u := range l.Users {
			if u.Password != secretPlaceholder {
				continue
			}
			orig, ok := saved[[2]string{l.Name, u.Username}]
			if !ok {
				return placeholderErr("listener "+l.Name, "a new user or a renamed listener needs its own password")
			}
			ls[i].Users[j].Password = orig
		}
	}
	return nil
}

// nodeSecrets lists n's non-empty secrets.
func nodeSecrets(n node.Node) []string {
	var out []string
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	add(n.UUID)
	add(n.Password)
	add(n.ObfsPassword)
	add(n.PrivateKey)
	add(n.PrivateKeyPassphrase)
	if n.WireGuard != nil {
		add(n.WireGuard.PrivateKey)
		for _, p := range n.WireGuard.Peers {
			add(p.PreSharedKey)
		}
		if n.WireGuard.Amnezia != nil {
			add(n.WireGuard.Amnezia.HeaderProtectionKey)
		}
	}
	if n.ShadowTLS != nil {
		add(n.ShadowTLS.Password)
	}
	return out
}

// maskURI replaces the credentials in a share link with ***. When they are
// encoded (ss userinfo in base64, a vmess JSON payload) and so cannot be
// cut out, everything but the scheme and the #name is replaced.
func maskURI(uri string) string {
	n, err := node.ParseSavedURI(uri)
	if err != nil {
		return wholeMasked(uri, "")
	}
	secrets := nodeSecrets(*n)
	if len(secrets) == 0 {
		return uri
	}
	out := uri
	for _, s := range secrets {
		for _, form := range []string{s, url.QueryEscape(s), url.PathEscape(s), url.UserPassword("", s).String()[1:]} {
			if form != "" {
				out = strings.ReplaceAll(out, form, secretPlaceholder)
			}
		}
	}
	// The masked link must not give away any secret, however encoded.
	if revealsSecret(out, secrets) {
		return wholeMasked(uri, n.Name)
	}
	return out
}

// revealsSecret: s still contains, or decodes to, one of the secrets.
func revealsSecret(s string, secrets []string) bool {
	for _, x := range secrets {
		if strings.Contains(s, x) {
			return true
		}
	}
	if n, err := node.ParseSavedURI(s); err == nil {
		got := nodeSecrets(*n)
		for _, x := range secrets {
			for _, g := range got {
				if g == x {
					return true
				}
			}
		}
	}
	return false
}

// wholeMasked keeps only the scheme and the #name of a link. A link whose
// name is inside its encoded payload (vmess) gets it as #name, so the
// masked link still says which node it is.
func wholeMasked(uri, name string) string {
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok {
		return secretPlaceholder
	}
	frag := ""
	if i := strings.LastIndex(rest, "#"); i >= 0 {
		frag = rest[i:]
	} else if name != "" {
		frag = "#" + url.PathEscape(name)
	}
	return scheme + "://" + secretPlaceholder + frag
}

// mergeSecrets puts the secrets of cur back into p where p, a profile that
// was read without secrets, still has placeholders: by node name for node
// fields and links, by subscription name for URLs. A placeholder that has
// no original (a new or renamed node or subscription, a link changed while
// masked) is an error: it must never be saved as a password. It returns
// what it kept, for keepSecrets.
func mergeSecrets(p, cur *profile.Profile) (keptSecrets, error) {
	var kept keptSecrets
	if err := mergeDNSResolverURLs(p, cur); err != nil {
		return kept, err
	}
	nodes, err := mergeEntrySecrets(p.Proxies, cur.Proxies)
	if err != nil {
		return kept, err
	}
	kept.nodes = nodes
	if err := mergeListenerSecrets(p.Listeners, cur.Listeners); err != nil {
		return kept, err
	}
	if err := mergeLANSecret(p, cur); err != nil {
		return kept, err
	}
	for i := range p.Overrides {
		k, err := mergeOverrideSecrets(&p.Overrides[i], cur.Overrides)
		if err != nil {
			return kept, err
		}
		kept.add(k)
	}
	subs := map[string]string{}
	for _, s := range cur.Subscriptions {
		subs[s.Name] = s.URL
	}
	for i, s := range p.Subscriptions {
		if !strings.HasSuffix(s.URL, "…") {
			continue
		}
		if orig, ok := subs[s.Name]; ok && MaskURL(orig) == s.URL {
			p.Subscriptions[i].URL = orig
			continue
		}
		return kept, placeholderErr(s.Name, "a new or renamed subscription needs its full address")
	}
	return kept, nil
}

// mergeEntrySecrets puts the saved secrets back into entries (by node
// name, from cur) where they are placeholders, and returns the names of
// the nodes it put secrets back into.
func mergeEntrySecrets(entries, cur []profile.ProxyEntry) ([]string, error) {
	var kept []string
	byName := map[string]profile.ProxyEntry{}
	for _, e := range cur {
		byName[entryName(e)] = e
	}
	for i, e := range entries {
		name := entryName(e)
		orig, ok := byName[name]
		if e.URI != "" {
			if !strings.Contains(e.URI, secretPlaceholder) {
				continue
			}
			if ok && orig.URI != "" && maskURI(orig.URI) == e.URI {
				entries[i].URI = orig.URI
				kept = append(kept, name)
				continue
			}
			return nil, placeholderErr(name, "show secrets and edit the link with them, or paste the full link")
		}
		if !hasPlaceholder(e.Node) {
			continue
		}
		if !ok {
			return nil, placeholderErr(name, "a new or renamed node needs its own password or key")
		}
		on, err := orig.Resolve()
		if err != nil {
			return nil, placeholderErr(name, "show secrets and edit with them")
		}
		// A saved secret goes only where it went before: changing the
		// protocol, server, port, SNI or host needs the secret again.
		if !sameDestination(e.Node, on) {
			return nil, placeholderErr(name, "the node now goes to another server; give its password or key again")
		}
		n := &entries[i].Node
		if t := n.Transport; t != nil && hasHeaderPlaceholder(t.Headers) {
			tc := *t
			tc.Headers = map[string]string{}
			for k, v := range t.Headers {
				if v == secretPlaceholder {
					ov, ok := "", false
					if on.Transport != nil {
						ov, ok = on.Transport.Headers[k]
					}
					if !ok {
						return nil, placeholderErr(name, "header "+k+" has no saved value; give the value")
					}
					v = ov
				}
				tc.Headers[k] = v
			}
			n.Transport = &tc
		}
		keep := func(dst *string, src string) bool {
			if *dst == secretPlaceholder {
				if src == "" {
					return false
				}
				*dst = src
			}
			return true
		}
		ok = keep(&n.UUID, on.UUID) && keep(&n.Password, on.Password) && keep(&n.ObfsPassword, on.ObfsPassword) &&
			keep(&n.PrivateKey, on.PrivateKey) && keep(&n.PrivateKeyPassphrase, on.PrivateKeyPassphrase)
		if ok && n.WireGuard != nil {
			w := *n.WireGuard
			w.Peers = append([]node.WireGuardPeer(nil), w.Peers...)
			var ow node.WireGuard
			if on.WireGuard != nil {
				ow = *on.WireGuard
			}
			ok = keep(&w.PrivateKey, ow.PrivateKey)
			for j := range w.Peers {
				psk := ""
				if j < len(ow.Peers) {
					psk = ow.Peers[j].PreSharedKey
				}
				ok = ok && keep(&w.Peers[j].PreSharedKey, psk)
			}
			if w.Amnezia != nil {
				a := *w.Amnezia
				hpk := ""
				if ow.Amnezia != nil {
					hpk = ow.Amnezia.HeaderProtectionKey
				}
				ok = ok && keep(&a.HeaderProtectionKey, hpk)
				w.Amnezia = &a
			}
			n.WireGuard = &w
		}
		if ok && n.ShadowTLS != nil {
			st := *n.ShadowTLS
			src := ""
			if on.ShadowTLS != nil {
				src = on.ShadowTLS.Password
			}
			ok = keep(&st.Password, src)
			n.ShadowTLS = &st
		}
		if !ok {
			return nil, placeholderErr(name, "show secrets and edit with them")
		}
		kept = append(kept, name)
	}
	return kept, nil
}

// entryName is the name of a profile node entry, also for a share link
// that carries its name after #.
func entryName(e profile.ProxyEntry) string {
	if e.Name != "" || e.URI == "" {
		return e.Name
	}
	if n, err := node.ParseSavedURI(e.URI); err == nil {
		return n.Name
	}
	if i := strings.LastIndex(e.URI, "#"); i >= 0 {
		name, err := url.PathUnescape(e.URI[i+1:])
		if err == nil {
			return name
		}
		return e.URI[i+1:]
	}
	return ""
}

// sameDestination is node.SameDestination.
func sameDestination(a, b node.Node) bool { return node.SameDestination(a, b) }

func hasHeaderPlaceholder(h map[string]string) bool {
	for _, v := range h {
		if v == secretPlaceholder {
			return true
		}
	}
	return false
}

// hasPlaceholder: one of n's secret fields (or a transport header) is
// the placeholder.
func hasPlaceholder(n node.Node) bool {
	if n.Transport != nil && hasHeaderPlaceholder(n.Transport.Headers) {
		return true
	}
	for _, s := range []string{n.UUID, n.Password, n.ObfsPassword, n.PrivateKey, n.PrivateKeyPassphrase} {
		if s == secretPlaceholder {
			return true
		}
	}
	if n.WireGuard != nil {
		if n.WireGuard.PrivateKey == secretPlaceholder {
			return true
		}
		for _, p := range n.WireGuard.Peers {
			if p.PreSharedKey == secretPlaceholder {
				return true
			}
		}
		if a := n.WireGuard.Amnezia; a != nil && a.HeaderProtectionKey == secretPlaceholder {
			return true
		}
	}
	return n.ShadowTLS != nil && n.ShadowTLS.Password == secretPlaceholder
}

func placeholderErr(name, hint string) error {
	return reason(errorf(api.CodeInvalid, hint, "%q still has a hidden secret (%s) and no saved one to keep", name, secretPlaceholder),
		api.ReasonSecretPlaceholder, "name", name)
}
