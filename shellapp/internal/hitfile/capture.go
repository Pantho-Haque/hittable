package hitfile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Capture: a .hit file's "capture" object names variables to take from its
// response — a JSONPath into the body ($.data.token), header:Name or
// cookie:name. After a 2xx response the values are merged into
// env.local.json beside env.json, which every Hittable tool layers over
// env.json and which is never committed. The web app does the same
// (utils/capture.ts); both run testdata/capture_cases.json.

// CaptureResult is what one response yielded. Values holds only the rules
// that produced a value; every other rule has a warning, "NAME: reason".
type CaptureResult struct {
	Values   map[string]string
	Warnings []string
}

// Names returns the captured variable names, sorted.
func (c CaptureResult) Names() []string {
	names := make([]string, 0, len(c.Values))
	for k := range c.Values {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// ApplyCapture evaluates rules against resp. A response that is not 2xx
// captures nothing, so a failed login never replaces a working token.
func ApplyCapture(rules map[string]string, resp *Response) CaptureResult {
	res := CaptureResult{Values: map[string]string{}}
	if len(rules) == 0 || resp == nil || !resp.Ok {
		return res
	}
	names := make([]string, 0, len(rules))
	for k := range rules {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		v, err := captureOne(name, strings.TrimSpace(rules[name]), resp)
		if err != nil {
			res.Warnings = append(res.Warnings, name+": "+err.Error())
			continue
		}
		res.Values[name] = v
	}
	return res
}

func captureOne(name, src string, resp *Response) (string, error) {
	switch {
	case strings.TrimSpace(name) == "" || strings.ContainsFunc(name, func(r rune) bool { return r == '<' || r == '>' || unicode.IsSpace(r) }):
		return "", fmt.Errorf("not a usable variable name")
	case name == ProductionVar:
		// A response must never be able to switch the production guard off.
		return "", fmt.Errorf("%s cannot be captured", ProductionVar)
	}
	lower := strings.ToLower(src)
	switch {
	case strings.HasPrefix(lower, "header:"):
		want := strings.TrimSpace(src[len("header:"):])
		for k, v := range resp.Headers {
			if strings.EqualFold(k, want) {
				return v, nil
			}
		}
		return "", fmt.Errorf("no %s header in the response", want)
	case strings.HasPrefix(lower, "cookie:"):
		want := strings.TrimSpace(src[len("cookie:"):])
		if v, ok := resp.Cookies[want]; ok {
			return v, nil
		}
		return "", fmt.Errorf("the response set no %s cookie", want)
	case strings.HasPrefix(src, "$"):
		if _, isText := resp.Data.(string); isText || resp.Data == nil {
			return "", fmt.Errorf("the response body is not JSON")
		}
		matches, err := QueryJSONPath(resp.Data, src)
		if err != nil {
			return "", fmt.Errorf("%s: %v", src, err)
		}
		switch len(matches) {
		case 0:
			return "", fmt.Errorf("%s matched nothing", src)
		case 1:
		default:
			return "", fmt.Errorf("%s matched %d values; point it at one", src, len(matches))
		}
		if matches[0] == nil {
			return "", fmt.Errorf("%s is null", src)
		}
		return captureString(matches[0]), nil
	}
	return "", fmt.Errorf("%q is not a $.path, header:Name or cookie:name", src)
}

// captureString is the variable text for a value: strings as they are,
// numbers and booleans as JavaScript's String() writes them, objects and
// arrays as compact JSON.
func captureString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		// ponytail: matches String(n) below 1e21; beyond that JS switches to
		// exponent form. No id or token is a number that large.
		if math.Abs(t) < 1e21 {
			return strconv.FormatFloat(t, 'f', -1, 64)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(buf.String(), "\n")
}

// MergeLocalEnv writes values into the env.local.json beside envPath, keeping
// its other keys, and makes sure hittable/.gitignore lists the file. A
// broken env.local.json is left alone rather than replaced.
func MergeLocalEnv(envPath string, values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	p := filepath.Join(filepath.Dir(envPath), LocalEnvFile)
	cur, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	out, err := MergeEnvJSON(cur, values)
	if err != nil {
		return err
	}
	if err := EnsureLocalEnvIgnored(filepath.Dir(envPath)); err != nil {
		return err
	}
	return os.WriteFile(p, out, 0o600)
}

// MergeEnvJSON returns the env file cur with values set, written by
// MarshalEnv. cur may be empty; anything but a flat JSON object is an error,
// so a file the user is halfway through editing is never replaced.
func MergeEnvJSON(cur []byte, values map[string]string) ([]byte, error) {
	env := map[string]string{}
	if len(bytes.TrimSpace(cur)) > 0 {
		if err := json.Unmarshal(cur, &env); err != nil {
			return nil, fmt.Errorf("%s is not a flat JSON object, so captured values were not saved: %w", LocalEnvFile, err)
		}
		if env == nil {
			env = map[string]string{}
		}
	}
	for k, v := range values {
		env[k] = v
	}
	return MarshalEnv(env)
}

// MarshalEnv renders an env file the way both apps write one: keys sorted,
// two-space indent, no HTML escaping, trailing newline.
func MarshalEnv(env map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(env); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// EnsureLocalEnvIgnored adds env.local.json to hittable/.gitignore unless a
// line already names it — the same rule as the web app's DirectoryService.
func EnsureLocalEnvIgnored(hittableDir string) error {
	p := filepath.Join(hittableDir, ".gitignore")
	cur, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(string(cur), "\n") {
		if strings.TrimPrefix(strings.TrimSpace(l), "/") == LocalEnvFile {
			return nil
		}
	}
	sep := ""
	if len(cur) > 0 && !bytes.HasSuffix(cur, []byte("\n")) {
		sep = "\n"
	}
	return os.WriteFile(p, append(cur, []byte(sep+LocalEnvFile+"\n")...), 0o644)
}
