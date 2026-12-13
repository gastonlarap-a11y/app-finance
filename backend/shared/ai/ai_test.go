//go:build !windows

package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The CLIs are replaced by shell scripts in a private folder: each logs its argv and stdin to
// $FAKE_LOG and answers by branch. The machine's real CLIs never run (system dirs cleared, PATH
// empty, home a temp folder).

const schema = `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`

func fakeRegistry(t *testing.T, scripts map[string]string) (*Registry, string) {
	t.Helper()
	bin, logDir := t.TempDir(), t.TempDir()
	t.Setenv("FAKE_LOG", logDir)
	for name, body := range scripts {
		script := "#!/bin/sh\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil { //nolint:gosec // a test script must be executable
			t.Fatal(err)
		}
	}
	reg := NewRegistry()
	reg.home = t.TempDir()
	reg.path = func() string { return "/usr/bin:/bin" } // the shell utilities the fake scripts use
	reg.system = nil
	reg.extra = []string{bin}
	reg.ollamaURL = "http://127.0.0.1:1" // nothing listens: Ollama is down unless a test serves it
	reg.timeout = 10 * time.Second
	reg.local = 10 * time.Second
	return reg, logDir
}

// logArgs records argv one per line and stdin, for the assertions.
const logArgs = `printf '%s\n' "$@" > "$FAKE_LOG/$(basename "$0").args"; cat > "$FAKE_LOG/$(basename "$0").stdin"`

func readLog(t *testing.T, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func req() Request {
	return Request{Instructions: "extrae", Input: "Compra por $23.990 en PARIS", Schema: json.RawMessage(schema)}
}

func TestClaudeExtractUsesTheSignInWithoutToolsAndPipesTheEmail(t *testing.T) {
	reg, logs := fakeRegistry(t, map[string]string{"claude": logArgs + `
echo '{"type":"result","is_error":false,"result":"{}","structured_output":{"ok":true}}'`})
	out, err := reg.Engine(Claude).Extract(context.Background(), req())
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if string(out) != `{"ok":true}` {
		t.Fatalf("answer = %s", out)
	}
	args := strings.Split(strings.TrimSpace(readLog(t, logs, "claude.args")), "\n")
	if slices.Contains(args, "--bare") {
		t.Fatal("--bare ignores the claude.ai sign-in and must never be passed")
	}
	for _, want := range []string{"-p", "--json-schema", "--tools", "--strict-mcp-config", "--setting-sources"} {
		if !slices.Contains(args, want) {
			t.Errorf("argv lacks %s: %q", want, args)
		}
	}
	if i := slices.Index(args, "--tools"); i < 0 || i+1 >= len(args) || args[i+1] != "" {
		t.Errorf("--tools must be given an empty list: %q", args)
	}
	if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "PARIS") }) {
		t.Error("the email reached argv; it must only travel through stdin")
	}
	if got := readLog(t, logs, "claude.stdin"); got != req().Input {
		t.Errorf("stdin = %q", got)
	}
}

func TestClaudeErrorsAreClassified(t *testing.T) {
	cases := map[string]Kind{
		`echo '{"is_error":true,"result":"Claude AI usage limit reached|1765600000"}'; exit 1`: KindUsageLimit,
		`echo '{"is_error":true,"result":"Invalid API key · Please run /login"}'; exit 1`:      KindSignedOut,
		`echo '{"is_error":false,"result":"No puedo ayudar con eso"}'`:                         KindNoOutput,
		`echo 'boom' >&2; exit 2`: KindFailed,
	}
	for script, want := range cases {
		reg, _ := fakeRegistry(t, map[string]string{"claude": "cat >/dev/null\n" + script})
		_, err := reg.Engine(Claude).Extract(context.Background(), req())
		if KindOf(err) != want {
			t.Errorf("%s → %v, want %s", script, err, want)
		}
	}
}

func TestClaudeDetect(t *testing.T) {
	reg, _ := fakeRegistry(t, map[string]string{"claude": `
case "$1" in
  --version) echo "2.1.346 (Claude Code)";;
  auth) echo '{"loggedIn": false}';;
esac`})
	st := reg.Engine(Claude).Detect(context.Background())
	if st.State != StateSignedOut || st.Version != "2.1.346 (Claude Code)" || st.Path == "" {
		t.Fatalf("status = %+v", st)
	}

	none, _ := fakeRegistry(t, nil)
	if st := none.Engine(Claude).Detect(context.Background()); st.State != StateNotInstalled {
		t.Fatalf("no binary → %s", st.State)
	}
	if _, err := none.Engine(Claude).Extract(context.Background(), req()); KindOf(err) != KindNotInstalled {
		t.Fatalf("Extract without the binary → %v", err)
	}
}

func TestCodexReadsTheAnswerFileAndRunsReadOnly(t *testing.T) {
	reg, logs := fakeRegistry(t, map[string]string{"codex": logArgs + `
out=""; prev=""
for a in "$@"; do [ "$prev" = "--output-last-message" ] && out="$a"; prev="$a"; done
printf '{"ok":true}\n' > "$out"`})
	out, err := reg.Engine(Codex).Extract(context.Background(), req())
	if err != nil || string(out) != `{"ok":true}` {
		t.Fatalf("Extract = %s, %v", out, err)
	}
	args := readLog(t, logs, "codex.args")
	for _, want := range []string{"exec\n", "--sandbox\nread-only\n", "--output-schema\n", "--ephemeral\n"} {
		if !strings.Contains(args, want) {
			t.Errorf("argv lacks %q:\n%s", want, args)
		}
	}
}

func TestCodexSignedOut(t *testing.T) {
	reg, _ := fakeRegistry(t, map[string]string{"codex": `[ "$1" = login ] && { echo "Not logged in"; exit 1; }; echo "codex-cli 0.177.3"`})
	if st := reg.Engine(Codex).Detect(context.Background()); st.State != StateSignedOut {
		t.Fatalf("status = %+v", st)
	}
}

func TestGeminiReadsStructuredOutputAndNeverSkipsPermissions(t *testing.T) {
	reg, logs := fakeRegistry(t, map[string]string{"agy": logArgs + `
cp entrada.txt "$FAKE_LOG/agy.input"
echo '{"status":"SUCCESS","response":"{}","structured_output":{"ok":true}}'`})
	out, err := reg.Engine(Gemini).Extract(context.Background(), req())
	if err != nil || string(out) != `{"ok":true}` {
		t.Fatalf("Extract = %s, %v", out, err)
	}
	if args := readLog(t, logs, "agy.args"); strings.Contains(args, "dangerously") || strings.Contains(args, "PARIS") {
		t.Fatalf("argv:\n%s", args)
	}
	if got := readLog(t, logs, "agy.input"); got != req().Input {
		t.Fatalf("the email must be in the work folder's %s, got %q", geminiInput, got)
	}

	quota, _ := fakeRegistry(t, map[string]string{"agy": `cat >/dev/null; echo '{"status":"ERROR","error":"RESOURCE_EXHAUSTED: quota exceeded"}'; exit 1`})
	if _, err := quota.Engine(Gemini).Extract(context.Background(), req()); KindOf(err) != KindUsageLimit {
		t.Fatalf("quota → %v", err)
	}
}

func TestContextFitsTheBatch(t *testing.T) {
	tests := []struct {
		name  string
		input int // bytes
		want  int
	}{
		{"short email", 2000, minContext},
		{"ten long emails", 42000, 20480},
		{"more than the cap", 200000, maxContext},
	}
	for _, tt := range tests {
		if got := contextFor("instrucciones", strings.Repeat("a", tt.input)); got != tt.want {
			t.Errorf("%s: contextFor = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestATimeoutKillsTheWholeTree(t *testing.T) {
	reg, _ := fakeRegistry(t, map[string]string{"claude": `sleep 30 & sleep 30; wait`})
	reg.timeout = 300 * time.Millisecond
	start := time.Now()
	_, err := reg.Engine(Claude).Extract(context.Background(), req())
	if KindOf(err) != KindTimeout {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(start); took > 8*time.Second {
		t.Fatalf("took %v: the process tree was not killed", took)
	}
}

func TestChildEnvOnlyReplacesPath(t *testing.T) {
	t.Setenv("SOME_VAR", "x")
	env := childEnv("/x/bin/claude", []string{"/a", "/b"})
	var paths []string
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			paths = append(paths, kv)
		}
	}
	if len(paths) != 1 || paths[0] != "PATH=/x/bin:/a:/b" {
		t.Fatalf("PATH entries = %q", paths)
	}
	if len(env) != len(os.Environ())-boolInt(os.Getenv("PATH") != "")+1 {
		t.Fatalf("childEnv added variables besides PATH")
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- Ollama -----------------------------------------------------------------------------------

func ollamaServer(t *testing.T, models []string, chat func(w http.ResponseWriter, body map[string]any)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			var tags ollamaTags
			for _, m := range models {
				tags.Models = append(tags.Models, struct {
					Name string `json:"name"`
				}{m})
			}
			_ = json.NewEncoder(w).Encode(tags)
		case "/api/chat":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("chat body: %v", err)
			}
			chat(w, body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOllamaExtractSendsTheSchemaAndTheEmailAsData(t *testing.T) {
	srv := ollamaServer(t, []string{"modelo:8b"}, func(w http.ResponseWriter, body map[string]any) {
		if body["model"] != "modelo:8b" || body["stream"] != false || body["think"] != false || body["format"] == nil {
			t.Errorf("body = %v", body)
		}
		if opts, _ := body["options"].(map[string]any); opts["num_ctx"] != float64(minContext) {
			t.Errorf("options = %v, want the window a short request needs", opts)
		}
		msgs, _ := body["messages"].([]any)
		if len(msgs) != 2 || msgs[1].(map[string]any)["content"] != req().Input {
			t.Errorf("messages = %v", msgs)
		}
		if system, _ := msgs[0].(map[string]any)["content"].(string); !strings.Contains(system, schema) {
			t.Errorf("the system prompt must spell out the schema: %q", system)
		}
		// A model that ignores format and wraps the object in a code fence.
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"` + "```json\\n" + `{\"ok\":true}\n` + "```" + `"}}`))
	})
	reg, _ := fakeRegistry(t, nil)
	reg.ollamaURL = srv.URL
	st := reg.Engine(Local).Detect(context.Background())
	if st.State != StateReady || !st.Local || len(st.Models) != 1 {
		t.Fatalf("status = %+v", st)
	}
	out, err := reg.Engine(Local).Extract(context.Background(), req())
	if err != nil || string(out) != `{"ok":true}` {
		t.Fatalf("Extract = %s, %v", out, err)
	}
}

func TestOllamaStates(t *testing.T) {
	empty := ollamaServer(t, nil, nil)
	reg, _ := fakeRegistry(t, nil)
	reg.ollamaURL = empty.URL
	if st := reg.Engine(Local).Detect(context.Background()); st.State != StateNoModel {
		t.Fatalf("no models → %s", st.State)
	}
	if _, err := reg.Engine(Local).Extract(context.Background(), req()); KindOf(err) != KindNoModel {
		t.Fatalf("Extract with no model → %v", err)
	}

	down, _ := fakeRegistry(t, nil)
	if st := down.Engine(Local).Detect(context.Background()); st.State != StateNotInstalled {
		t.Fatalf("no server, no binary → %s", st.State)
	}
	installed, _ := fakeRegistry(t, map[string]string{"ollama": "exit 0"})
	if st := installed.Engine(Local).Detect(context.Background()); st.State != StateServerDown {
		t.Fatalf("binary without server → %s", st.State)
	}
}

// ---- Registry ---------------------------------------------------------------------------------

func TestRegistryFallsBackOnlyWhenAllowed(t *testing.T) {
	scripts := map[string]string{
		"claude": `[ "$1" = auth ] && { echo '{"loggedIn":true}'; exit 0; }; [ "$1" = --version ] && exit 0
cat >/dev/null; echo '{"is_error":true,"result":"usage limit reached"}'; exit 1`,
		"codex": `[ "$1" = login ] && { echo "Logged in using ChatGPT"; exit 0; }; [ "$1" = --version ] && exit 0
out=""; prev=""; for a in "$@"; do [ "$prev" = "--output-last-message" ] && out="$a"; prev="$a"; done
cat >/dev/null; printf '{"ok":true}' > "$out"`,
	}
	reg, _ := fakeRegistry(t, scripts)
	ctx := context.Background()

	if _, _, err := reg.Extract(ctx, Choice{Engine: Claude}, req()); KindOf(err) != KindUsageLimit {
		t.Fatalf("without fallback → %v", err)
	}
	out, used, err := reg.Extract(ctx, Choice{Engine: Claude, Fallback: true}, req())
	if err != nil || used != Codex || string(out) != `{"ok":true}` {
		t.Fatalf("with fallback → %s %s %v", out, used, err)
	}
	if _, used, err := reg.Extract(ctx, Choice{Engine: Auto}, req()); err != nil || used != Codex {
		t.Fatalf("auto → %s %v", used, err)
	}
	if _, _, err := reg.Extract(ctx, Choice{Engine: Auto, LocalOnly: true}, req()); KindOf(err) != KindNotInstalled {
		t.Fatalf("local only with no local engine → %v", err)
	}
	if _, _, err := reg.Extract(ctx, Choice{Engine: Claude, LocalOnly: true}, req()); KindOf(err) != KindNotInstalled {
		t.Fatalf("local only must never run Claude → %v", err)
	}
}

func TestRegistryStopsOnAnAnswerAnotherTryWouldRepeat(t *testing.T) {
	reg, logs := fakeRegistry(t, map[string]string{
		"claude": `[ "$1" = auth ] && { echo '{"loggedIn":true}'; exit 0; }; [ "$1" = --version ] && exit 0
cat >/dev/null; echo '{"is_error":false,"result":"no"}'`,
		"codex": `[ "$1" = login ] && exit 0; [ "$1" = --version ] && exit 0; touch "$FAKE_LOG/codex-ran"`,
	})
	if _, _, err := reg.Extract(context.Background(), Choice{Engine: Auto, Fallback: true}, req()); KindOf(err) != KindNoOutput {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(logs, "codex-ran")); err == nil {
		t.Fatal("a refused extraction was retried on another engine")
	}
}

func TestRegistryKeepsTheChosenModelOffFallbacks(t *testing.T) {
	reg, logs := fakeRegistry(t, map[string]string{
		"claude": `[ "$1" = auth ] && { echo '{"loggedIn":true}'; exit 0; }; [ "$1" = --version ] && exit 0
cat >/dev/null; echo '{"is_error":true,"result":"usage limit reached"}'; exit 1`,
		"codex": `[ "$1" = login ] && { echo "Logged in using ChatGPT"; exit 0; }; [ "$1" = --version ] && exit 0
printf '%s\n' "$@" > "$FAKE_LOG/codex.args"
out=""; prev=""; for a in "$@"; do [ "$prev" = "--output-last-message" ] && out="$a"; prev="$a"; done
cat >/dev/null; printf '{"ok":true}' > "$out"`,
	})
	r := req()
	r.Model = "opus"
	if _, used, err := reg.Extract(context.Background(), Choice{Engine: Claude, Fallback: true}, r); err != nil || used != Codex {
		t.Fatalf("fallback → %s %v", used, err)
	}
	if args := readLog(t, logs, "codex.args"); strings.Contains(args, "opus") || strings.Contains(args, "--model") {
		t.Fatalf("Claude's model reached Codex:\n%s", args)
	}
}

// The model lists the settings page offers come from each CLI's own catalog: Codex's picker
// entries ("list"), Antigravity's name column; anything that could read as a flag is dropped.
func TestModelListsFromTheCLIs(t *testing.T) {
	codex := `{"models":[{"slug":"model-a","visibility":"list"},{"slug":"hidden-b","visibility":"hide"},{"slug":"--evil","visibility":"list"}]}`
	if got := codexModels(codex); !slices.Equal(got, []string{"model-a"}) {
		t.Errorf("codexModels = %v", got)
	}
	if got := codexModels("not json"); got != nil {
		t.Errorf("codexModels(garbage) = %v, want none", got)
	}
	agy := "Fetching available models...\nmodel-x-high\tModel X (High)\nmodel-y\tModel Y\n-flag\tBad\n"
	if got := agyModels(agy); !slices.Equal(got, []string{"model-x-high", "model-y"}) {
		t.Errorf("agyModels = %v", got)
	}
}

func TestOnlyWellFormedModelsReachTheCommandLine(t *testing.T) {
	for _, c := range []struct {
		name string
		want bool
	}{
		{"sonnet", true}, {"gpt-6-luna", true}, {"gemma4:e4b", true}, {"org/model", true},
		{"--tools", false}, {"two words", false}, {"", false},
	} {
		if got := ValidModel(c.name); got != c.want {
			t.Errorf("ValidModel(%q) = %v, want %v", c.name, got, c.want)
		}
	}
	if got := withModel([]string{"-p"}, "--model", "--dangerously-skip-permissions"); !slices.Equal(got, []string{"-p"}) {
		t.Errorf("withModel kept a flag-like model: %v", got)
	}
	if got := withModel([]string{"-p"}, "--model", "opus"); !slices.Equal(got, []string{"-p", "--model", "opus"}) {
		t.Errorf("withModel = %v", got)
	}
}

// The model lists are for the settings page (Catalog) only: the readiness check every read
// runs (Statuses) never asks for them.
func TestCatalogListsModelsButStatusesDoNot(t *testing.T) {
	reg, logs := fakeRegistry(t, map[string]string{
		"codex": `[ "$1" = login ] && { echo "Logged in using ChatGPT"; exit 0; }; [ "$1" = --version ] && exit 0
[ "$1" = debug ] && { touch "$FAKE_LOG/listed"; echo '{"models":[{"slug":"model-a","visibility":"list"}]}'; exit 0; }
exit 1`,
	})
	codexOf := func(sts []Status) Status {
		for _, st := range sts {
			if st.ID == Codex {
				return st
			}
		}
		t.Fatal("no codex status")
		return Status{}
	}
	if st := codexOf(reg.Statuses(context.Background())); st.State != StateReady || st.Models != nil {
		t.Fatalf("Statuses codex = %+v, want ready without models", st)
	}
	if _, err := os.Stat(filepath.Join(logs, "listed")); err == nil {
		t.Fatal("Statuses asked the CLI for its models")
	}
	if st := codexOf(reg.Catalog(context.Background())); !slices.Equal(st.Models, []string{"model-a"}) {
		t.Fatalf("Catalog codex models = %v", st.Models)
	}
}
