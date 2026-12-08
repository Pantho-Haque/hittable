import { describe, it, expect } from "vitest";
import fs from "node:fs";
import path from "node:path";
import { applyCapture, cookieMap, mergeEnvJson, parseCaptureRules, type CaptureResponse } from "@/utils/capture";

const ROOT = path.resolve(__dirname, "../../..");
const WEB = path.join(ROOT, "tests/unit/fixtures/capture.cases.json");
const GO = path.join(ROOT, "shellapp/internal/hitfile/testdata/capture_cases.json");
type Case = { name: string; response: CaptureResponse; capture: Record<string, string>; values: Record<string, string>; warn: string[] };
const cases: Case[] = JSON.parse(fs.readFileSync(WEB, "utf8"));

describe("applyCapture: the cases shared with the terminal app", () => {
  it("both apps test against the same cases", () => {
    expect(fs.readFileSync(GO, "utf8")).toBe(fs.readFileSync(WEB, "utf8"));
  });

  for (const c of cases) {
    it(c.name, () => {
      const res = applyCapture(c.capture, c.response);
      expect(res.values).toEqual(c.values);
      expect(res.warnings.map((w) => w.slice(0, w.indexOf(": "))).sort()).toEqual(c.warn);
    });
  }
});

describe("capture helpers", () => {
  it("reads the browser extension's cookie list and the proxy's cookie map", () => {
    expect(cookieMap([{ name: "sid", value: "a" }, { name: "x", value: 1 }])).toEqual({ sid: "a", x: "1" });
    expect(cookieMap({ sid: "a" })).toEqual({ sid: "a" });
    expect(cookieMap(undefined)).toEqual({});
    expect(applyCapture({ S: "cookie:sid" }, { ok: true, cookies: [{ name: "sid", value: "from-ext" }] }).values).toEqual({ S: "from-ext" });
  });

  it("parses the Capture tab text", () => {
    expect(parseCaptureRules("")).toEqual({});
    expect(parseCaptureRules('{"T":"$.t"}')).toEqual({ T: "$.t" });
    expect(parseCaptureRules("{oops")).toBeUndefined();
    expect(parseCaptureRules("[1]")).toBeUndefined();
  });

  it("merges into env.local.json like the terminal app: sorted keys, two spaces, trailing newline", () => {
    // The same expectation as TestMergeLocalEnv in shellapp/internal/hitfile.
    expect(mergeEnvJson('{"KEEP":"me","TOKEN":"old"}', { TOKEN: "new", SID: "<s>" })).toBe(
      '{\n  "KEEP": "me",\n  "SID": "<s>",\n  "TOKEN": "new"\n}\n',
    );
    expect(mergeEnvJson("", { A: "1" })).toBe('{\n  "A": "1"\n}\n');
    expect(() => mergeEnvJson("{broken", { A: "1" })).toThrow();
    expect(() => mergeEnvJson("[1]", { A: "1" })).toThrow();
  });
});
