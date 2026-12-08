// Capture: a .hit file's "capture" object names variables to take from its
// response — a JSONPath into the body ($.data.token), header:Name or
// cookie:name. After a 2xx response the values are merged into
// hittable/env.local.json, which every Hittable tool layers over env.json and
// which is never committed. The terminal app does the same
// (shellapp/internal/hitfile/capture.go); both run the same cases
// (tests/unit/fixtures/capture.cases.json).
import { queryJsonPath } from "@/utils/jsonPath";
import { PRODUCTION_VAR } from "@/utils/productionGuard";

export type CaptureResponse = {
  ok?: boolean;
  data?: unknown;
  headers?: unknown;
  cookies?: unknown;
};

/** Values holds only the rules that produced a value; every other rule has a warning, "NAME: reason". */
export type CaptureResult = { values: Record<string, string>; warnings: string[] };

const asMap = (v: unknown): Record<string, unknown> =>
  v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, unknown>) : {};

/**
 * Cookies as name → value. The proxy sends a map; the browser extension sends
 * chrome.cookies entries ({ name, value }).
 */
export function cookieMap(cookies: unknown): Record<string, string> {
  if (Array.isArray(cookies)) {
    const out: Record<string, string> = {};
    for (const c of cookies) if (c && typeof c.name === "string") out[c.name] = String(c.value ?? "");
    return out;
  }
  return Object.fromEntries(Object.entries(asMap(cookies)).map(([k, v]) => [k, String(v)]));
}

/** The variable text for a value: strings as they are, other scalars as String(), objects and arrays as compact JSON. */
function captureString(v: unknown): string {
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return JSON.stringify(v);
}

function captureOne(name: string, src: string, res: CaptureResponse): string {
  if (!name.trim() || /[<>\s]/.test(name)) throw new Error("not a usable variable name");
  // A response must never be able to switch the production guard off.
  if (name === PRODUCTION_VAR) throw new Error(`${PRODUCTION_VAR} cannot be captured`);
  const lower = src.toLowerCase();
  if (lower.startsWith("header:")) {
    const want = src.slice("header:".length).trim();
    const hit = Object.entries(asMap(res.headers)).find(([k]) => k.toLowerCase() === want.toLowerCase());
    if (!hit) throw new Error(`no ${want} header in the response`);
    return String(hit[1]);
  }
  if (lower.startsWith("cookie:")) {
    const want = src.slice("cookie:".length).trim();
    const cookies = cookieMap(res.cookies);
    if (!Object.hasOwn(cookies, want)) throw new Error(`the response set no ${want} cookie`);
    return cookies[want];
  }
  if (src.startsWith("$")) {
    if (typeof res.data === "string" || res.data === undefined || res.data === null) throw new Error("the response body is not JSON");
    const q = queryJsonPath(res.data, src);
    if (!q.ok) throw new Error(`${src}: ${q.error}`);
    if (q.matches.length === 0) throw new Error(`${src} matched nothing`);
    // Several matches would be picked by object key order, which differs
    // between the apps; refusing keeps them in step.
    if (q.matches.length > 1) throw new Error(`${src} matched ${q.matches.length} values; point it at one`);
    if (q.matches[0] === null) throw new Error(`${src} is null`);
    return captureString(q.matches[0]);
  }
  throw new Error(`"${src}" is not a $.path, header:Name or cookie:name`);
}

/** Evaluate rules against a response. One that is not 2xx captures nothing, so a failed login never replaces a working token. */
export function applyCapture(rules: Record<string, string> | undefined, res: CaptureResponse | null): CaptureResult {
  const out: CaptureResult = { values: {}, warnings: [] };
  if (!rules || !res || !res.ok) return out;
  for (const name of Object.keys(rules).sort()) {
    try {
      out.values[name] = captureOne(name, String(rules[name] ?? "").trim(), res);
    } catch (err) {
      out.warnings.push(`${name}: ${(err as Error).message}`);
    }
  }
  return out;
}

/** The capture rules in the Capture tab's text, or undefined when it is not a JSON object. */
export function parseCaptureRules(text: string | undefined): Record<string, string> | undefined {
  try {
    const v = JSON.parse(text?.trim() || "{}");
    if (!v || typeof v !== "object" || Array.isArray(v)) return undefined;
    return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, String(x)]));
  } catch {
    return undefined;
  }
}

/**
 * env.local.json text with values set, written as both apps write env files:
 * keys sorted, two-space indent, trailing newline. Throws when the current
 * text is not a flat JSON object, so a file being edited is never replaced.
 */
export function mergeEnvJson(current: string, values: Record<string, string>): string {
  let env: Record<string, unknown> = {};
  if (current.trim()) {
    const parsed = JSON.parse(current);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error("env.local.json is not a flat JSON object");
    env = parsed;
  }
  const merged: Record<string, unknown> = { ...env, ...values };
  const sorted = Object.fromEntries(Object.keys(merged).sort().map((k) => [k, merged[k]]));
  return JSON.stringify(sorted, null, 2) + "\n";
}
