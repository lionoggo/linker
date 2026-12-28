package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// XHTTP is Xray's HTTP-based transport ("xhttp", formerly "splithttp").
// A node keeps its host, path and mode in Transport, and every other
// setting in Transport.Extra with Xray's own names, as the "extra" object
// of a share link carries them.

// XHTTPExtraKeys are the settings of an xhttp "extra" Linker passes on to
// the core: scalars (numbers, ranges as "1-10", strings, booleans).
// XHTTPXMUXKeys are those inside its "xmux" object. Others are left out.
var (
	XHTTPExtraKeys = []string{"xPaddingBytes", "xPaddingObfsMode", "xPaddingKey", "xPaddingHeader", "xPaddingPlacement", "xPaddingMethod",
		"uplinkHTTPMethod", "sessionPlacement", "sessionKey", "seqPlacement", "seqKey", "uplinkDataPlacement", "uplinkDataKey", "uplinkChunkSize",
		"noGRPCHeader", "noSSEHeader", "scMaxEachPostBytes", "scMinPostsIntervalMs", "scMaxBufferedPosts", "scStreamUpServerSecs"}
	XHTTPXMUXKeys = []string{"maxConcurrency", "maxConnections", "cMaxReuseTimes", "hMaxRequestTimes", "hMaxReusableSecs", "hKeepAlivePeriod"}
)

// xhttpOwnKeys are the settings Transport holds itself; an "extra" object
// that repeats them does not override them (Xray ignores them there too).
var xhttpOwnKeys = []string{"host", "path", "mode"}

// setXHTTPExtra reads a share link's xhttp "extra" (a JSON object) into
// tr: its headers into Headers, the rest into Extra.
func (tr *Transport) setXHTTPExtra(raw []byte) error {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return errors.New("not a JSON object")
	}
	for _, k := range xhttpOwnKeys {
		delete(m, k)
	}
	if h, ok := m["headers"].(map[string]any); ok {
		for k, v := range h {
			s, ok := v.(string)
			if !ok {
				continue
			}
			if strings.EqualFold(k, "host") {
				if tr.Host == "" {
					tr.Host = s
				}
				continue
			}
			if tr.Headers == nil {
				tr.Headers = map[string]string{}
			}
			tr.Headers[k] = s
		}
		delete(m, "headers")
	}
	if len(m) > 0 {
		tr.Extra = m
	}
	return nil
}

// clashXHTTPKeys map mihomo's xhttp-opts names to Xray's.
var clashXHTTPKeys = map[string]string{
	"no-grpc-header":           "noGRPCHeader",
	"no-sse-header":            "noSSEHeader",
	"x-padding-bytes":          "xPaddingBytes",
	"sc-max-each-post-bytes":   "scMaxEachPostBytes",
	"sc-min-posts-interval-ms": "scMinPostsIntervalMs",
	"sc-max-buffered-posts":    "scMaxBufferedPosts",
	"sc-stream-up-server-secs": "scStreamUpServerSecs",
}

// clashXMUXKeys map mihomo's reuse-settings names to Xray's xmux ones.
var clashXMUXKeys = map[string]string{
	"max-concurrency":     "maxConcurrency",
	"max-connections":     "maxConnections",
	"c-max-reuse-times":   "cMaxReuseTimes",
	"h-max-request-times": "hMaxRequestTimes",
	"h-max-reusable-secs": "hMaxReusableSecs",
	"h-keep-alive-period": "hKeepAlivePeriod",
}

// clashXHTTP reads mihomo's xhttp-opts.
func clashXHTTP(o ClashProxy) (*Transport, error) {
	tr := &Transport{Type: "xhttp", Host: o.str("host"), Path: o.str("path"), Mode: o.str("mode")}
	for k := range o.sub("headers") {
		if strings.EqualFold(k, "host") {
			if tr.Host == "" {
				tr.Host = o.sub("headers").str(k)
			}
			continue
		}
		if tr.Headers == nil {
			tr.Headers = map[string]string{}
		}
		tr.Headers[k] = o.sub("headers").str(k)
	}
	extra := map[string]any{}
	for ck, xk := range clashXHTTPKeys {
		if v, ok := o[ck]; ok {
			extra[xk] = v
		}
	}
	reuse := o.sub("reuse-settings")
	if len(reuse) == 0 {
		reuse = o.sub("xmux")
	}
	if len(reuse) > 0 {
		x := map[string]any{}
		for ck, xk := range clashXMUXKeys {
			if v, ok := reuse[ck]; ok {
				x[xk] = v
			}
		}
		if len(x) > 0 {
			extra["xmux"] = x
		}
	}
	if _, ok := o["download-settings"]; ok {
		return nil, errors.New("xhttp download-settings (a separate download server) are not supported")
	}
	if len(extra) > 0 {
		tr.Extra = extra
	}
	return tr, nil
}

// clashXHTTPOpts writes tr as mihomo's xhttp-opts; settings mihomo has no
// name for are reported in lost.
func clashXHTTPOpts(tr *Transport) (opts map[string]any, lost []string) {
	opts = map[string]any{}
	if tr.Path != "" {
		opts["path"] = tr.Path
	}
	if tr.Host != "" {
		opts["host"] = tr.Host
	}
	if tr.Mode != "" {
		opts["mode"] = tr.Mode
	}
	if len(tr.Headers) > 0 {
		h := map[string]any{}
		for k, v := range tr.Headers {
			h[k] = v
		}
		opts["headers"] = h
	}
	back := map[string]string{}
	for ck, xk := range clashXHTTPKeys {
		back[xk] = ck
	}
	xmuxBack := map[string]string{}
	for ck, xk := range clashXMUXKeys {
		xmuxBack[xk] = ck
	}
	for k, v := range tr.Extra {
		if ck, ok := back[k]; ok {
			opts[ck] = v
			continue
		}
		if k == "xmux" {
			if m, ok := v.(map[string]any); ok {
				r := map[string]any{}
				for xk, xv := range m {
					if ck, ok := xmuxBack[xk]; ok {
						r[ck] = xv
					} else {
						lost = append(lost, "xhttp xmux "+xk)
					}
				}
				if len(r) > 0 {
					opts["reuse-settings"] = r
				}
				continue
			}
		}
		lost = append(lost, "xhttp "+k)
	}
	sort.Strings(lost)
	return opts, lost
}

// xhttpExtraJSON is tr's extra as a share link carries it, with the
// headers inside (a link has no other place for them).
func xhttpExtraJSON(tr *Transport) (string, error) {
	m := map[string]any{}
	for k, v := range tr.Extra {
		m[k] = v
	}
	if len(tr.Headers) > 0 {
		m["headers"] = tr.Headers
	}
	if len(m) == 0 {
		return "", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("xhttp extra: %w", err)
	}
	return string(b), nil
}
