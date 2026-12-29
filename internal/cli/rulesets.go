package cli

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

func humanRuleSets(w io.Writer, v any) {
	l := v.(api.RuleSetList)
	if len(l.RuleSets) == 0 {
		fmt.Fprintln(w, "no downloaded rule sets")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tLOADED\tUPDATED\tSIZE\tSOURCE")
	for _, r := range l.RuleSets {
		updated := "never"
		if !r.UpdatedAt.IsZero() {
			updated = r.UpdatedAt.Local().Format("2006-01-02 15:04")
		}
		size := "-"
		if r.Bytes > 0 {
			size = bytes(r.Bytes)
		}
		if r.Rules > 0 {
			size += fmt.Sprintf(" (%d rules)", r.Rules)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.Kind, r.Loaded, updated, size, r.Source)
		if r.Error != "" {
			fmt.Fprintf(tw, "  last update failed (%s): %s\t\t\t\t\t\n", r.TriedAt.Local().Format(time.DateTime), r.Error)
		}
	}
	_ = tw.Flush()
	if l.HelperOutdated {
		fmt.Fprintln(w, "the Linker Helper is outdated: until it is updated (`linker helper update`), a changed rule set restarts the core and connections reconnect")
	}
}

func humanRuleSetUpdate(w io.Writer, v any) {
	r := v.(api.RuleSetUpdateResult)
	for _, it := range r.Results {
		switch {
		case r.DryRun:
			fmt.Fprintf(w, "%s: would download\n", it.Name)
		case it.Error != "":
			fmt.Fprintf(w, "%s: failed, the copy from before is kept: %s\n", it.Name, it.Error)
		case it.Changed:
			fmt.Fprintf(w, "%s: updated (%s)\n", it.Name, bytes(it.Bytes))
		default:
			fmt.Fprintf(w, "%s: unchanged\n", it.Name)
		}
	}
	switch r.Reload {
	case "reloaded":
		fmt.Fprintf(w, "core reloaded: %s\n", r.ReloadReason)
	case "would_reload":
		fmt.Fprintf(w, "would reload the core: %s\n", r.ReloadReason)
	default:
		if !r.DryRun {
			fmt.Fprintln(w, "no reload: copies change in place, connections stay")
		}
	}
}
