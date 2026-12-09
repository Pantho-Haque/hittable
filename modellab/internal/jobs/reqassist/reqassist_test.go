package reqassist

import (
	"encoding/json"
	"strings"
	"testing"
)

const canary = "sk-live-CANARY-7f3a9"

// Secret values never reach the model: env values are not passed in at all,
// and credential headers are redacted in both prompts.
func TestNoSecretReachesThePrompt(t *testing.T) {
	headers := map[string]string{
		"Authorization": "Bearer " + canary, "X-Api-Key": canary, "Cookie": "s=" + canary,
		"Content-Type": "application/json",
	}
	body := BodyRequest(BodyInput{Instruction: "create a user", Method: "POST", URL: "<<BASE_URL>>/users", Headers: headers, EnvKeys: []string{"BASE_URL", "TOKEN"}})
	explain := ExplainRequest(ExplainInput{Method: "GET", URL: "/me", Status: 401, StatusText: "Unauthorized", Headers: headers, Body: `{"error":"expired"}`})
	for _, req := range []string{dump(t, body), dump(t, explain)} {
		if strings.Contains(req, canary) {
			t.Fatalf("a secret reached the prompt:\n%s", req)
		}
		if !strings.Contains(req, "<redacted>") || !strings.Contains(req, "application/json") {
			t.Fatalf("headers not rendered as expected:\n%s", req)
		}
	}
	if !strings.Contains(dump(t, body), "BASE_URL, TOKEN") {
		t.Fatal("env key names should be listed")
	}
}

func TestBodyRequestAsksForJSONWithoutThinking(t *testing.T) {
	r := BodyRequest(BodyInput{Instruction: "x"})
	if r.Format != "json" || !r.NoThinking || r.MaxTokens == 0 {
		t.Fatalf("request = %+v", r)
	}
}

func TestParseBody(t *testing.T) {
	cases := map[string]string{
		`{"name":"Ada","id":"<<USER_ID>>"}`:            "{\n  \"id\": \"<<USER_ID>>\",\n  \"name\": \"Ada\"\n}",
		"```json\n{\"a\":1}\n```":                      "{\n  \"a\": 1\n}",
		"Here you go: {\"a\": [1, 2]} hope that helps": "{\n  \"a\": [\n    1,\n    2\n  ]\n}",
		// cut off by max_tokens: kept up to the last complete item, brackets closed
		`{"title":"Bread","items":[{"n":"Eggs"},{"n":"Gin`: "{\n  \"items\": [\n    {\n      \"n\": \"Eggs\"\n    }\n  ],\n  \"title\": \"Bread\"\n}",
		`{"a":"x, \"y\"","b":[1,2,3`:                       "{\n  \"a\": \"x, \\\"y\\\"\",\n  \"b\": [\n    1,\n    2\n  ]\n}",
	}
	for in, want := range cases {
		got, err := ParseBody(in)
		if err != nil || got != want {
			t.Errorf("ParseBody(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"no json here", `{"a":`} {
		if _, err := ParseBody(bad); err == nil {
			t.Errorf("ParseBody(%q) should fail", bad)
		}
	}
}

func TestBodyComplete(t *testing.T) {
	if !BodyComplete("```json\n{\"a\":1}\n```") || BodyComplete(`{"a":[1,2`) {
		t.Fatal("BodyComplete must accept a whole object and refuse a cut-off one")
	}
}

func TestExplainTruncatesALongBody(t *testing.T) {
	r := ExplainRequest(ExplainInput{Status: 500, Body: strings.Repeat("x", MaxExplainBody*2)})
	if n := len(r.Messages[0].Content); n > MaxExplainBody+400 {
		t.Fatalf("prompt is %d bytes", n)
	}
}

func dump(t *testing.T, v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
