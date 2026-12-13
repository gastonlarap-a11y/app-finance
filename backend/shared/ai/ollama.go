package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ollamaEngine talks to a local Ollama server: free, offline, and the only engine whose text never
// leaves this computer. `format` asks for the schema, but it is not trusted to hold: measured with
// Ollama 0.32.6 and qwen3.6:27b-coding-mxfp8, the model ignored it (a bare "23990", or a number
// where the schema said string). So the schema is also spelled out in the system prompt, thinking
// is turned off (36 s → 1 s for the same answer), and the first JSON object in the reply is taken;
// the caller's validation is what actually holds the fields.
type ollamaEngine struct{ reg *Registry }

func (o *ollamaEngine) ID() EngineID { return Local }

type ollamaTags struct {
	Models []struct {
		Name string `json:"name"`
	} `json:"models"`
}

// models lists the pulled models; an error means the server did not answer.
func (o *ollamaEngine) models(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.reg.ollamaURL+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.reg.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }() // read-only body
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ollama answered %s", resp.Status)
	}
	var tags ollamaTags
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxOutput)).Decode(&tags); err != nil {
		return nil, fmt.Errorf("reading ollama's models: %w", err)
	}
	names := make([]string, 0, len(tags.Models))
	for _, m := range tags.Models {
		names = append(names, m.Name)
	}
	return names, nil
}

func (o *ollamaEngine) Detect(ctx context.Context) Status {
	st := Status{ID: Local, Label: "IA local (Ollama)", Path: o.reg.ollamaURL, Local: true}
	probe, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	models, err := o.models(probe)
	switch {
	case err != nil && findBinary("ollama", o.reg.dirs()) == "":
		st.State = StateNotInstalled
	case err != nil:
		st.State, st.Detail = StateServerDown, "Abre la app Ollama (o ejecuta «ollama serve»)."
	case len(models) == 0:
		st.State, st.Detail = StateNoModel, "Descarga un modelo para usar la IA local."
	default:
		st.State, st.Models = StateReady, models
	}
	return st
}

func (o *ollamaEngine) Extract(ctx context.Context, req Request) (json.RawMessage, error) {
	run, cancel := context.WithTimeout(ctx, o.reg.local)
	defer cancel()
	model := strings.TrimSpace(req.Model)
	if model == "" {
		models, err := o.models(run)
		if err != nil {
			return nil, &Error{Engine: Local, Kind: KindServerDown, Err: err}
		}
		if len(models) == 0 {
			return nil, &Error{Engine: Local, Kind: KindNoModel}
		}
		model = models[0]
	}
	system := req.Instructions + "\n\nResponde SOLO con un objeto JSON que cumpla este JSON Schema, sin texto alrededor:\n" + string(req.Schema)
	body, err := json.Marshal(map[string]any{
		"model":  model,
		"stream": false,
		"think":  false,
		"format": req.Schema,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": req.Input},
		},
		"options": map[string]any{"temperature": 0, "num_ctx": contextFor(system, req.Input)},
	})
	if err != nil {
		return nil, &Error{Engine: Local, Kind: KindFailed, Err: err}
	}
	httpReq, err := http.NewRequestWithContext(run, http.MethodPost, o.reg.ollamaURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, &Error{Engine: Local, Kind: KindFailed, Err: err}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := o.reg.http.Do(httpReq)
	if err != nil {
		if errors.Is(run.Err(), context.DeadlineExceeded) {
			return nil, &Error{Engine: Local, Kind: KindTimeout, Err: err}
		}
		return nil, &Error{Engine: Local, Kind: KindServerDown, Err: err}
	}
	defer func() { _ = resp.Body.Close() }() // read-only body
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxOutput)).Decode(&out); err != nil {
		return nil, &Error{Engine: Local, Kind: KindFailed, Err: fmt.Errorf("reading ollama's answer (%s): %w", resp.Status, err)}
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, &Error{Engine: Local, Kind: KindNoModel, Detail: out.Error}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &Error{Engine: Local, Kind: KindFailed, Detail: out.Error}
	}
	if obj, ok := firstObject(out.Message.Content); ok {
		return obj, nil
	}
	return nil, &Error{Engine: Local, Kind: KindNoOutput, Detail: lastLine(out.Message.Content)}
}

// Context window bounds for the local model, in tokens.
const (
	minContext = 8192
	maxContext = 32768
	// answerTokens leaves room for the JSON answer of a whole batch.
	answerTokens = 4096
)

// contextFor is the context window (num_ctx) one request needs: Ollama's default depends on the
// computer (4k tokens with little memory, https://docs.ollama.com/context-length), and a batch of
// emails longer than the window reaches the model cut. A token is counted as 3 bytes, on the
// safe side for Spanish, plus room for the answer, rounded up to 4k and kept within bounds: a
// smaller window loads faster and takes less memory.
func contextFor(system, input string) int {
	need := (len(system)+len(input))/3 + answerTokens
	need = (need + 4095) / 4096 * 4096
	return min(max(need, minContext), maxContext)
}

// firstObject is the first JSON object in s: the whole reply, or the span from its first "{" to
// its last "}" (a model that wraps the JSON in a code fence or a sentence).
func firstObject(s string) (json.RawMessage, bool) {
	s = strings.TrimSpace(s)
	if obj, ok := jsonObject([]byte(s)); ok {
		return obj, true
	}
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil, false
	}
	return jsonObject([]byte(s[start : end+1]))
}
