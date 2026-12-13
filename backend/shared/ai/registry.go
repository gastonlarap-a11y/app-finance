package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"
)

// DefaultTimeout bounds one extraction: a batch of emails takes a CLI some seconds to a minute.
const DefaultTimeout = 3 * time.Minute

// LocalTimeout bounds one extraction by the local model: on the person's own computer a large
// model reads a batch of emails in minutes, not seconds (a 27B model took ~20 s per email).
const LocalTimeout = 10 * time.Minute

// Registry builds the engines and picks one.
type Registry struct {
	home      string
	path      func() string // the inherited PATH, read on every search: an install made while the app runs must be found
	http      *http.Client
	ollamaURL string
	timeout   time.Duration
	local     time.Duration // the local model's timeout
	extra     []string      // test hook: directories searched first
	system    []string      // Homebrew & co.; tests clear it so the machine's real CLIs stay out
}

// NewRegistry is the registry for this computer.
func NewRegistry() *Registry {
	home, _ := os.UserHomeDir() // no home: the install dirs under it are simply not searched
	return &Registry{
		home:      home,
		path:      func() string { return os.Getenv("PATH") },
		http:      &http.Client{},
		ollamaURL: "http://127.0.0.1:11434",
		timeout:   DefaultTimeout,
		local:     LocalTimeout,
		system:    systemDirs,
	}
}

func (r *Registry) dirs() []string {
	return append(slices.Clone(r.extra), searchDirs(r.home, r.path(), r.system)...)
}

// Engine is the engine for id; nil for Auto or an unknown id.
func (r *Registry) Engine(id EngineID) Engine {
	switch id {
	case Claude:
		return claudeEngine(r)
	case Codex:
		return codexEngine(r)
	case Gemini:
		return geminiEngine(r)
	case Local:
		return &ollamaEngine{reg: r}
	}
	return nil
}

// Statuses detects every engine, concurrently, in Order.
func (r *Registry) Statuses(ctx context.Context) []Status {
	out := make([]Status, len(Order))
	var wg sync.WaitGroup
	for i, id := range Order {
		wg.Go(func() { out[i] = r.Engine(id).Detect(ctx) })
	}
	wg.Wait()
	return out
}

// Catalog is Statuses plus, for each ready CLI, the models it offers: for the settings page only
// (Extract's readiness check stays on the quick Statuses).
func (r *Registry) Catalog(ctx context.Context) []Status {
	out := r.Statuses(ctx)
	var wg sync.WaitGroup
	for i := range out {
		lister, ok := r.Engine(out[i].ID).(interface {
			Models(ctx context.Context) []string
		})
		if ok && out[i].State == StateReady {
			wg.Go(func() { out[i].Models = lister.Models(ctx) })
		}
	}
	wg.Wait()
	return out
}

// Choice is how the person set the engine up.
type Choice struct {
	Engine    EngineID // Auto or one engine
	LocalOnly bool     // never send the text off this computer
	Fallback  bool     // when the chosen engine fails for a passing reason, try the next ready one
}

// candidates are the engines to try, in order, for choice.
func (r *Registry) candidates(ctx context.Context, choice Choice) []EngineID {
	allowed := func(id EngineID) bool { return !choice.LocalOnly || id == Local }
	var out []EngineID
	if choice.Engine != Auto && Valid(choice.Engine) && allowed(choice.Engine) {
		out = append(out, choice.Engine)
		if !choice.Fallback {
			return out
		}
	}
	for _, st := range r.Statuses(ctx) {
		if st.State == StateReady && allowed(st.ID) && !slices.Contains(out, st.ID) {
			out = append(out, st.ID)
		}
	}
	return out
}

// Extract runs req on the chosen engine, falling back as choice allows. It answers the JSON and
// the engine that produced it. A failure that another try would repeat (KindNoOutput) is returned
// at once; with no engine to try it answers KindNotInstalled. req.Model is used only by the
// engine the person chose, never by a fallback.
func (r *Registry) Extract(ctx context.Context, choice Choice, req Request) (json.RawMessage, EngineID, error) {
	ids := r.candidates(ctx, choice)
	if len(ids) == 0 {
		return nil, "", &Error{Engine: choice.Engine, Kind: KindNotInstalled, Detail: "no hay ninguna IA lista"}
	}
	var lastErr error
	for _, id := range ids {
		try := req
		if id != choice.Engine {
			try.Model = "" // a model name belongs to the engine it was chosen for
		}
		out, err := r.Engine(id).Extract(ctx, try)
		if err == nil {
			return out, id, nil
		}
		lastErr = err
		if !Transient(err) || ctx.Err() != nil {
			break
		}
	}
	return nil, "", lastErr
}
