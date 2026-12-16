// toYAML writes JSON-like data (maps, lists, strings, numbers, booleans)
// as block YAML, for showing a profile part to edit as text. Reading YAML
// back is the daemon's job (it checks it too), so there is no parser here.
// Strings that YAML could read as something else are quoted (JSON quoting
// is valid YAML).

const reserved = /^(true|false|yes|no|on|off|null|~|y|n)$/i;
const plain = /^[A-Za-z0-9_\p{L}\p{Emoji_Presentation}][A-Za-z0-9_\p{L}\p{Emoji_Presentation} .\/@+()-]*$/u;
const number = /^[-+]?(\d[\d_]*)?(\.\d*)?([eE][-+]?\d+)?$|^0x|^0o/;

function scalar(v: unknown): string {
  if (v === null || v === undefined) return "null";
  if (typeof v === "string") {
    if (v === "" || !plain.test(v) || /\s$/.test(v) || reserved.test(v) || number.test(v)) return JSON.stringify(v);
    return v;
  }
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return JSON.stringify(v);
}

const isMap = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const empty = (v: unknown) => (Array.isArray(v) ? v.length === 0 : isMap(v) ? Object.keys(v).length === 0 : false);

function block(v: unknown, pad: string): string[] {
  if (Array.isArray(v)) {
    const out: string[] = [];
    for (const item of v) {
      if ((isMap(item) || Array.isArray(item)) && !empty(item)) {
        const inner = block(item, pad + "  ");
        out.push(pad + "- " + inner[0].slice(pad.length + 2), ...inner.slice(1));
      } else out.push(pad + "- " + (empty(item) ? (Array.isArray(item) ? "[]" : "{}") : scalar(item)));
    }
    return out;
  }
  if (isMap(v)) {
    const out: string[] = [];
    for (const [k, x] of Object.entries(v)) {
      if (x === undefined) continue;
      const key = scalar(k);
      if ((isMap(x) || Array.isArray(x)) && !empty(x)) out.push(pad + key + ":", ...block(x, pad + "  "));
      else out.push(pad + key + ": " + (empty(x) ? (Array.isArray(x) ? "[]" : "{}") : scalar(x)));
    }
    return out;
  }
  return [pad + scalar(v)];
}

export function toYAML(v: unknown): string {
  return block(v, "").join("\n") + "\n";
}
