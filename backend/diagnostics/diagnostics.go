package diagnostics

import (
	"context"
	"log/slog"
)

// DiagnosticsService receives frontend error reports: render errors from the
// React ErrorBoundary and promise rejections no handler caught (lib/unhandled.ts).
type DiagnosticsService struct{}

func NewDiagnosticsService() *DiagnosticsService { return &DiagnosticsService{} }

func (s *DiagnosticsService) ServiceName() string { return "DiagnosticsService" }

// ReportError is bound to TypeScript; message starts with what failed
// ("render error: …", "unhandled rejection: …").
func (s *DiagnosticsService) ReportError(ctx context.Context, message string, stack string) error {
	slog.Error("frontend error", "message", message, "stack", stack)
	return nil
}
