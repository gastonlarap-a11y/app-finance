// Package ai reaches the AI the person already has on this computer — the Claude Code, Codex
// and Antigravity (Gemini) CLIs signed in with their own accounts, or a local Ollama model — to
// turn untrusted text into JSON held to a schema. It never calls a paid API and never holds a key:
// each CLI uses its own sign-in, Ollama needs none.
//
// The pattern follows CodeFlow's backend/ai (code-flow-go), reduced to the one operation this app
// needs: a single, tool-less, structured extraction. Desktop only — a browser cannot spawn a CLI.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// EngineID names an engine in the settings.
type EngineID string

// The engines, in the order "Automático" tries them: the strongest extraction first, the local
// model last (it is the one that may not be running or may have no model pulled).
const (
	Claude EngineID = "claude"
	Codex  EngineID = "codex"
	Gemini EngineID = "gemini"
	Local  EngineID = "ollama"
)

// Auto is the preference that picks the first ready engine in Order.
const Auto EngineID = "auto"

// Order is the "Automático" preference order.
var Order = []EngineID{Claude, Codex, Gemini, Local}

// Valid reports whether id names an engine or Auto.
func Valid(id EngineID) bool {
	return id == Auto || id == Claude || id == Codex || id == Gemini || id == Local
}

// State is what Detect found.
type State string

const (
	StateReady        State = "ready"
	StateNotInstalled State = "not_installed"
	StateSignedOut    State = "signed_out"
	StateServerDown   State = "server_down" // Ollama installed, its server not running
	StateNoModel      State = "no_model"    // Ollama running with no model pulled
)

// Status is one engine as this computer has it.
type Status struct {
	ID      EngineID `json:"id"`
	Label   string   `json:"label"`
	State   State    `json:"state"`
	Version string   `json:"version"`
	Path    string   `json:"path"`   // the binary found, or the Ollama endpoint
	Detail  string   `json:"detail"` // a short note for the settings card
	Models  []string `json:"models"` // the models it offers (Ollama's pulled ones, the CLIs' lists); empty = only its default
	Local   bool     `json:"local"`  // the text never leaves this computer
}

// Request is one extraction. Instructions are ours and go on the command line; Input is the
// untrusted text (an email) and always goes through stdin or a request body, never argv: argv is
// readable by every process of the user and has a length limit.
type Request struct {
	Instructions string
	Input        string
	Schema       json.RawMessage
	Model        string // "" = the engine's default
}

// Engine is one way to reach a model.
type Engine interface {
	ID() EngineID
	Detect(ctx context.Context) Status
	// Extract answers the JSON the model produced for req, already checked to be a JSON object.
	// It is the model's claim, not a fact: the caller validates every field.
	Extract(ctx context.Context, req Request) (json.RawMessage, error)
}

// Kind classifies a failure so the caller can pause, fall back or report.
type Kind string

const (
	KindNotInstalled Kind = "not_installed"
	KindSignedOut    Kind = "signed_out"
	KindUsageLimit   Kind = "usage_limit"
	KindNoModel      Kind = "no_model"
	KindServerDown   Kind = "server_down"
	KindTimeout      Kind = "timeout"
	KindNoOutput     Kind = "no_output" // refused, or answered without the structured result
	KindFailed       Kind = "failed"
)

// Error is a failed extraction.
type Error struct {
	Engine EngineID
	Kind   Kind
	Detail string
	Err    error
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("%s: %s", e.Engine, e.Kind)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	if e.Err != nil {
		msg += ": " + e.Err.Error()
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf is the Kind of err, KindFailed for an error this package did not classify.
func KindOf(err error) Kind {
	if aiErr, ok := errors.AsType[*Error](err); ok {
		return aiErr.Kind
	}
	return KindFailed
}

// Transient reports whether retrying later (or with another engine) can help: everything but a
// model that answered without the structured result, which another try of the same text would
// most likely repeat.
func Transient(err error) bool {
	return KindOf(err) != KindNoOutput
}

// jsonObject checks that raw is a JSON object, the only shape a schema here describes.
func jsonObject(raw []byte) (json.RawMessage, bool) {
	var probe map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &probe) != nil {
		return nil, false
	}
	return json.RawMessage(raw), true
}
