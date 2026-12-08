import { THitFileContent } from "@/types";

// The order a .hit file's keys are written in, shared with the terminal app
// (shellapp/internal/hitfile/schema.go). `capture` is left out when empty, so
// files without captures are unchanged; keys neither app knows follow, sorted.
const HIT_FILE_KEYS = ["method", "url", "headers", "params", "body", "capture", "response"] as const;

const flatStrings = (v: unknown): Record<string, string> | undefined =>
  v && typeof v === "object" && !Array.isArray(v)
    ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, typeof x === "string" ? x : String(x)]))
    : undefined;

export function parseHitFile(content: string): THitFileContent {
  try {
    const parsed = JSON.parse(content);
    const extra: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(parsed ?? {})) {
      if (!(HIT_FILE_KEYS as readonly string[]).includes(k)) extra[k] = v;
    }
    const capture = flatStrings(parsed.capture);
    return {
      method: parsed.method ?? "GET",
      url: parsed.url ?? "",
      headers: parsed.headers ?? {},
      params: parsed.params ?? {},
      body: parsed.body ?? "",
      ...(capture && Object.keys(capture).length ? { capture } : {}),
      response: parsed.response ?? null,
      ...(Object.keys(extra).length ? { extra } : {}),
    };
  } catch {
    return {
      method: "GET",
      url: "",
      headers: {},
      params: {},
      body: "",
      response: null,
    };
  }
}

export function serializeHitFile(content: THitFileContent): string {
  const ordered: Record<string, unknown> = {};
  for (const key of HIT_FILE_KEYS) {
    if (key === "capture") {
      if (content.capture && Object.keys(content.capture).length) ordered.capture = content.capture;
      continue;
    }
    ordered[key] = content[key];
  }
  const extra = content.extra ?? {};
  for (const key of Object.keys(extra).sort()) {
    if (!(HIT_FILE_KEYS as readonly string[]).includes(key)) ordered[key] = extra[key];
  }
  return JSON.stringify(ordered, null, 2) + "\n";
}
