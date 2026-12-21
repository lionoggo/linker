import type { Request, RuleSample } from "./api";
import { goTo } from "./state";

export interface RuleNavigation {
  index?: number;
  revision?: string;
  layer?: string;
  sample: RuleSample;
}

let pending: RuleNavigation | undefined;

// The request and its loaded-config reference travel together. Rules checks
// the revision before opening an indexed editor; no offline match is guessed.
export function inspectRequestRule(r: Request, editable = true) {
  pending = {
    index: editable ? r.rule_index : undefined,
    revision: r.rule_revision,
    layer: editable ? r.layer : undefined,
    sample: {
      host: r.host || r.dest_ip || "",
      process: r.process,
      port: Number(r.dest_port) || undefined,
      network: r.network,
      ips: r.dest_ip ? [r.dest_ip] : undefined,
    },
  };
  goTo("rules");
  window.dispatchEvent(new Event("linker-rule-navigation"));
}

export function takeRuleNavigation() {
  const result = pending;
  pending = undefined;
  return result;
}
