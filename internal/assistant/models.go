package assistant

import (
	"slices"
	"strings"
	"unicode"

	"github.com/chenhg5/linker/internal/api"
)

// Providers.
const (
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"
)

// DefaultModel is the model used until the person picks another: they pay
// with their own key, so the default is the everyday model.
const DefaultModel = "claude-sonnet-5-5"

// DefaultEffort is how hard Anthropic models think (output_config.effort).
const DefaultEffort = "medium"

// DefaultOpenAIBase is the OpenAI-compatible base URL when none is given.
const DefaultOpenAIBase = "https://api.openai.com/v1"

// price is USD per million tokens.
type price struct {
	input, output, cacheRead, cacheWrite float64
}

// Models are the Anthropic models offered in the menu, with their list
// prices (USD per million tokens, as of December 2026). Costs shown are
// estimates from this table.
var models = []struct {
	id, name string
	price
}{
	{"claude-sonnet-5-5", "Claude Sonnet 5.5", price{2, 10, 0.10, 2.5}},
	{"claude-opus-5-5", "Claude Opus 5.5", price{4, 20, 0.20, 5}},
	{"claude-haiku-5-5", "Claude Haiku 5.5", price{0.10, 0.50, 0.01, 0.125}},
}

// Models lists the models the app offers.
func Models() []api.AssistantModel {
	out := make([]api.AssistantModel, 0, len(models))
	for _, m := range models {
		out = append(out, api.AssistantModel{Provider: ProviderAnthropic, ID: m.id, Name: m.name, Input: m.input, Output: m.output, Default: m.id == DefaultModel})
	}
	return out
}

func priceOf(provider, model string) (price, bool) {
	if provider != ProviderAnthropic {
		return price{}, false
	}
	for _, m := range models {
		if m.id == model {
			return m.price, true
		}
	}
	return price{}, false
}

// cost estimates the cost of u on this model (0 when unknown).
func cost(provider, model string, u api.AssistantUsage) float64 {
	p, ok := priceOf(provider, model)
	if !ok {
		return 0
	}
	return (float64(u.Input)*p.input + float64(u.Output)*p.output + float64(u.CacheRead)*p.cacheRead + float64(u.CacheWrite)*p.cacheWrite) / 1e6
}

// fallbackModels are the models that take server-side refusal fallbacks.
func fallbackOK(model string) bool {
	for _, p := range []string{"claude-sonnet-5-5", "claude-opus-5", "claude-fable-5", "claude-mythos-5"} {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

// MaxModels is how many model ids one setting may list.
const MaxModels = 8

// modelList splits a model setting into its ids: separated by commas
// (also Chinese ones), semicolons or spaces, with quotes around an id
// dropped, empties and repeats left out. "qwen-plus, qwen-flash" is two.
func modelList(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(",，、;；", r) }) {
		f = strings.Trim(f, "\"'`“”‘’")
		if f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// modelIDOK says whether id can be a model's id: not too long, printable,
// no quotes. Services use letters, digits and - _ . : / @ +.
func modelIDOK(id string) bool {
	if id == "" || len(id) > 200 {
		return false
	}
	for _, r := range id {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) || strings.ContainsRune("\"'`“”‘’", r) {
			return false
		}
	}
	return true
}
