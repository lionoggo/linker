package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/chenhg5/linker/internal/api"
)

func previewRuleEdit(ctx context.Context, e *Env) (any, error) {
	req := api.RuleEdit{Kind: e.Str("kind"), Rule: e.Str("rule"), Category: e.Str("category"), Policy: e.Str("policy"), BeforeRule: e.Str("before-rule")}
	index, from, to, position := e.Int("index"), e.Int("from"), e.Int("to"), e.Int("position")
	if index >= 0 {
		req.Index = &index
	}
	if from >= 0 {
		req.From = &from
	}
	if to >= 0 {
		req.To = &to
	}
	if req.Kind == "add" && position >= 0 {
		req.Position = &position
	}
	return do[api.RuleEditPreview](ctx, e, http.MethodPost, "/v1/rules/preview", req)
}

func humanRuleEditPreview(w io.Writer, v any) {
	p := v.(api.RuleEditPreview)
	fmt.Fprintf(w, "preview %s · changed=%v · can_apply=%v · expires %s\n", p.PreviewID, p.Changed, p.CanApply, p.ExpiresAt.Local().Format("15:04:05"))
	if p.Rule != nil {
		fmt.Fprintf(w, "rule %d: %s\n", p.Index, p.Rule.Line)
	}
	if p.Shadow != nil {
		fmt.Fprintf(w, "covered by %s %s\n", p.Shadow.Layer, p.Shadow.Rule)
	}
	for _, r := range p.Impacts {
		fmt.Fprintf(w, "%-30s %s -> %s (certain=%v)\n", r.Host, r.Before.Policy, r.After.Policy, r.Certain)
	}
}

func applyRuleEdit(ctx context.Context, e *Env) (any, error) {
	var out api.RuleEditResult
	if err := call(ctx, e, http.MethodPost, "/v1/rules/apply", api.RuleEditApply{PreviewID: e.Str("preview-id"), DryRun: dry(e)}, &out); err != nil {
		return nil, err
	}
	if out.Error != nil {
		copy := *out.Error
		copy.Details = append(append([]string(nil), copy.Details...), "saved="+fmt.Sprint(out.Saved), "revision="+out.Revision, "backup_id="+out.BackupID)
		return out, &copy
	}
	return out, nil
}

func humanRuleEditResult(w io.Writer, v any) {
	r := v.(api.RuleEditResult)
	fmt.Fprintln(w, r.Summary)
	fmt.Fprintf(w, "saved=%v · live=%v · changed=%v\n", r.Saved, r.Live, r.Changed)
	if r.BackupID != "" {
		fmt.Fprintf(w, "recovery point: %s\n", r.BackupID)
	}
}
