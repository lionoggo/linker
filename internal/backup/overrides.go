package backup

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/chenhg5/linker/internal/profile"
)

// Overrides carry secrets in two places: the nodes they add (like any
// node) and transport.headers values in their patches (a token). A public
// backup leaves both out, listed as omissions, and a restore puts them
// back from the current override of the same name, as for proxies.

const (
	omitOverrideNode    = "override_node"
	omitOverrideHeaders = "override_headers"
	headersKey          = "transport.headers"
)

func overrideNodeName(override, node string) string { return override + " / " + node }
func overridePatchName(override string, i int) string {
	return fmt.Sprintf("%s / patch %d", override, i)
}

// patchHeaders is a patch's transport.headers as strings, and whether
// it has any.
func patchHeaders(pt profile.NodePatch) (map[string]string, bool) {
	v, ok := pt.Set[headersKey]
	if !ok {
		return nil, false
	}
	out := map[string]string{}
	switch x := v.(type) {
	case map[string]string:
		maps.Copy(out, x)
	case map[string]any:
		for k, e := range x {
			out[k] = fmt.Sprint(e)
		}
	}
	return out, true
}

func redactOverrides(d *Document, cp *profile.Profile) {
	for i := range cp.Overrides {
		o := &cp.Overrides[i]
		if o.Nodes == nil {
			continue
		}
		for j := range o.Nodes.Add {
			n := o.Nodes.Add[j].Node
			d.Omitted = append(d.Omitted, Omission{Kind: omitOverrideNode, Name: overrideNodeName(o.Name, n.Name), Identity: digest(d.Salt, publicNode(n)), Required: required(n)})
			o.Nodes.Add[j].Node = publicNode(n)
		}
		for j, pt := range o.Nodes.Patch {
			h, ok := patchHeaders(pt)
			if !ok {
				continue
			}
			d.Omitted = append(d.Omitted, Omission{Kind: omitOverrideHeaders, Name: overridePatchName(o.Name, j), Identity: digest(d.Salt, h)})
			blank := map[string]any{}
			for k := range h {
				blank[k] = ""
			}
			set := maps.Clone(pt.Set)
			set[headersKey] = blank
			o.Nodes.Patch[j].Set = set
		}
	}
}

// prepareOverrides puts the omitted override secrets back from cur and
// lists what it could not. A backup made before overrides were redacted
// has no override omissions: its overrides are taken as they are.
func prepareOverrides(d *Document, p, cur *profile.Profile, omissions map[string]Omission) ([]string, error) {
	issues := []string{}
	curOv := map[string]profile.Override{}
	for _, o := range cur.Overrides {
		curOv[o.Name] = o
	}
	for i := range p.Overrides {
		o := &p.Overrides[i]
		if o.Nodes == nil {
			continue
		}
		c, hasCur := curOv[o.Name]
		for j := range o.Nodes.Add {
			e := &o.Nodes.Add[j]
			key := omitOverrideNode + ":" + overrideNodeName(o.Name, e.Node.Name)
			om, ok := omissions[key]
			if !ok {
				continue
			}
			delete(omissions, key)
			n := e.Node
			if e.URI != "" || !reflect.DeepEqual(n, publicNode(n)) || om.Identity != digest(d.Salt, publicNode(n)) {
				// Override omissions came with the new redaction: no
				// legacy form.
				return nil, errors.New("invalid public override node or omission metadata")
			}
			var orig *profile.ProxyEntry
			if hasCur && c.Nodes != nil {
				if k := slices.IndexFunc(c.Nodes.Add, func(ce profile.ProxyEntry) bool {
					return ce.Node.Name == n.Name && digest(d.Salt, publicNode(ce.Node)) == om.Identity
				}); k >= 0 {
					orig = &c.Nodes.Add[k]
				}
			}
			if orig == nil || !slices.Equal(intersection(om.Required, required(orig.Node)), om.Required) {
				if len(om.Required) > 0 {
					issues = append(issues, "override node: "+overrideNodeName(o.Name, n.Name))
				}
				continue
			}
			nodeSecrets(&e.Node, orig.Node)
		}
		for j := range o.Nodes.Patch {
			pt := &o.Nodes.Patch[j]
			key := omitOverrideHeaders + ":" + overridePatchName(o.Name, j)
			om, ok := omissions[key]
			if !ok {
				continue
			}
			delete(omissions, key)
			h, has := patchHeaders(*pt)
			if !has {
				return nil, errors.New("invalid override header omission metadata")
			}
			for _, v := range h {
				if v != "" {
					return nil, errors.New("public backup contains override header values")
				}
			}
			var found map[string]string
			if hasCur && c.Nodes != nil && j < len(c.Nodes.Patch) && c.Nodes.Patch[j].Match == pt.Match {
				if ch, ok := patchHeaders(c.Nodes.Patch[j]); ok && digest(d.Salt, ch) == om.Identity {
					found = ch
				}
			}
			if found == nil {
				issues = append(issues, "override headers: "+overridePatchName(o.Name, j))
				continue
			}
			set := maps.Clone(pt.Set)
			set[headersKey] = found
			pt.Set = set
		}
	}
	for _, om := range omissions {
		if om.Kind == omitOverrideNode || om.Kind == omitOverrideHeaders {
			return nil, errors.New("override omission without its override")
		}
	}
	return issues, nil
}
