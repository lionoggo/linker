package cli

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/chenhg5/linker/internal/api"
)

// unlockWord is one service's result in a line of text: "netflix JP",
// "netflix (own titles) US", "claude ✗", "gemini ?", "chatgpt ! timeout",
// "claude ! failed (tls)".
func unlockWord(id string, r api.UnlockResult) string {
	w := id
	switch r.Status {
	case api.UnlockPartial:
		w += " (own titles)"
	case api.UnlockBlocked:
		w += " ✗"
	case api.UnlockUnknown:
		return w + " ?"
	case api.UnlockError:
		if r.Cause != "" {
			return w + " ! " + r.Error + " (" + r.Cause + ")"
		}
		return w + " ! " + r.Error
	}
	if r.Region != "" {
		w += " " + r.Region
	}
	return w
}

// humanUnlockResults writes one line per node: its services and regions.
func humanUnlockResults(w io.Writer, results map[string]map[string]api.UnlockResult, order []string) {
	lines := make([]string, 0, len(results))
	for l := range results {
		lines = append(lines, l)
	}
	sort.Strings(lines)
	for _, l := range lines {
		ids := make([]string, 0, len(results[l]))
		for id := range results[l] {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool {
			a, b := slices.Index(order, ids[i]), slices.Index(order, ids[j])
			if a != b {
				return a >= 0 && (b < 0 || a < b)
			}
			return ids[i] < ids[j]
		})
		words := make([]string, len(ids))
		for i, id := range ids {
			words[i] = unlockWord(id, results[l][id])
		}
		fmt.Fprintf(w, "%s: %s\n", l, strings.Join(words, " · "))
	}
}

func humanUnlockCheck(w io.Writer, v any) {
	c := v.(api.UnlockCheck)
	if c.DryRun {
		lines := make([]string, 0, len(c.Pending))
		for l := range c.Pending {
			lines = append(lines, l)
		}
		sort.Strings(lines)
		for _, l := range lines {
			fmt.Fprintf(w, "would check %s: %s\n", l, strings.Join(c.Pending[l], ", "))
		}
		if len(lines) == 0 {
			fmt.Fprintln(w, "nothing to check: every result is recent")
		}
	} else if len(c.Results) == 0 {
		fmt.Fprintln(w, "no lines checked")
	}
	if !c.DryRun {
		humanUnlockResults(w, c.Results, nil)
	}
	if c.Canceled {
		fmt.Fprintln(w, "the check was stopped before the end; what it had not checked is not kept")
	}
	skipped := 0
	for _, ids := range c.Skipped {
		skipped += len(ids)
	}
	if skipped > 0 {
		fmt.Fprintf(w, "%d results reused (checked recently; --force asks again)\n", skipped)
	}
	if len(c.RateLimited) > 0 {
		fmt.Fprintf(w, "asked to slow down: %s (try again later)\n", strings.Join(c.RateLimited, ", "))
	}
}

func humanUnlockList(w io.Writer, v any) {
	st := v.(api.UnlockState)
	var order []string
	for _, t := range st.Targets {
		order = append(order, t.ID)
		fmt.Fprintf(w, "%-16s %s (%s)\n", t.ID, t.Name, t.Category)
	}
	src := "built in"
	if st.List.Source != "builtin" {
		src = st.List.Source + ", " + st.List.Updated.Local().Format("2006-01-02 15:04")
	}
	fmt.Fprintf(w, "list: %s\n", src)
	if len(st.Results) > 0 {
		fmt.Fprintln(w)
		humanUnlockResults(w, st.Results, order)
	}
}

func humanUnlockUpdate(w io.Writer, v any) {
	u := v.(api.UnlockUpdate)
	verb := "switched to"
	switch {
	case u.DryRun:
		verb = "would switch to"
	case !u.Changed:
		verb = "unchanged:"
	}
	ids := make([]string, len(u.Targets))
	for i, t := range u.Targets {
		ids[i] = t.ID
	}
	fmt.Fprintf(w, "%s the list from %s (%d services: %s)\n", verb, u.List.Source, len(u.Targets), strings.Join(ids, ", "))
}
