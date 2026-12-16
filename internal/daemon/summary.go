package daemon

import (
	"errors"
	"fmt"

	"github.com/chenhg5/linker/internal/api"
)

// summary is what a change did: the English text that CLI and MCP show,
// and the code and values an app translates (api.Summaries).
type summary struct {
	code     string
	text     string
	args     map[string]string
	warnings []string
}

// sum makes a summary from its code, the English format and the values
// as name, value pairs; the format gets the values in that order. Writing
// all three in one call keeps the English text and the code together.
func sum(code, format string, kv ...any) summary {
	if len(kv)%2 != 0 {
		panic("sum: values come in name, value pairs")
	}
	m := summary{code: code}
	var vals []any
	for i := 0; i < len(kv); i += 2 {
		if m.args == nil {
			m.args = map[string]string{}
		}
		m.args[kv[i].(string)] = fmt.Sprint(kv[i+1])
		vals = append(vals, kv[i+1])
	}
	m.text = fmt.Sprintf(format, vals...)
	return m
}

// note is a summary whose English text is already written (say, by a
// describing function); kv are its values as name, value pairs.
func note(code, text string, kv ...any) summary {
	m := sum(code, "%s", "text", text)
	m.args = nil
	for i := 0; i+1 < len(kv); i += 2 {
		if m.args == nil {
			m.args = map[string]string{}
		}
		m.args[kv[i].(string)] = fmt.Sprint(kv[i+1])
	}
	return m
}

// warn returns the summary with warnings the change shows as well (next
// to the compiler's own).
func (m summary) warn(warnings ...string) summary {
	out := append([]string(nil), m.warnings...)
	for _, w := range warnings {
		if w != "" {
			out = append(out, w)
		}
	}
	m.warnings = out
	return m
}

// set writes the summary into ch.
func (m summary) set(ch *api.Change) {
	ch.Summary, ch.SummaryCode, ch.SummaryArgs = m.text, m.code, m.args
	ch.Warnings = append(ch.Warnings, m.warnings...)
}

// change is a Change carrying the summary. It changes something unless
// the caller says otherwise (ch.Changed = false where nothing is to do).
func (m summary) change(ch api.Change) api.Change {
	m.set(&ch)
	ch.Changed = true
	return ch
}

// unchanged marks ch as a change with nothing to do.
func unchanged(ch api.Change) api.Change {
	ch.Changed = false
	return ch
}

// reason marks e as a known problem (api.Reasons), with its values as
// name, value pairs.
func reason(e *api.Error, code string, kv ...any) *api.Error {
	e.ReasonCode = code
	for i := 0; i+1 < len(kv); i += 2 {
		if e.ReasonArgs == nil {
			e.ReasonArgs = map[string]string{}
		}
		e.ReasonArgs[kv[i].(string)] = fmt.Sprint(kv[i+1])
	}
	return e
}

// newGroup adds the optional new_group value (api.SumArgNewGroup): the
// change made a group for the choice. The English text says so too.
func (m summary) newGroup(group string) summary {
	if group == "" {
		return m
	}
	m.text += fmt.Sprintf(" (new group %q)", group)
	if m.args == nil {
		m.args = map[string]string{}
	}
	m.args[api.SumArgNewGroup] = group
	return m
}

// httpStatusError is a download answered with another status than 200 OK.
type httpStatusError struct {
	code   int
	status string // "404 Not Found"
}

func (e httpStatusError) Error() string { return "HTTP " + e.status }

// fetchError is a failed subscription fetch: its message (without the
// URL) and which known problem it is.
type fetchError struct {
	msg  string
	code string
	args map[string]string
}

func (e *fetchError) Error() string { return e.msg }

// fetchReason is the reason code and values of a fetch error, if known.
func fetchReason(err error) (string, map[string]string) {
	var fe *fetchError
	if errors.As(err, &fe) {
		return fe.code, fe.args
	}
	return "", nil
}

// subReason marks e with the reason of the fetch error behind it.
func subReason(e *api.Error, err error) *api.Error {
	e.ReasonCode, e.ReasonArgs = fetchReason(err)
	return e
}
