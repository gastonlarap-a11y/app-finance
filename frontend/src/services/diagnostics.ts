// Wrapper around the generated DiagnosticsService bindings: forwards frontend
// errors (render errors caught by the ErrorBoundary, rejections no handler
// caught) to the Go log (logs/app.log).
import { DiagnosticsService } from '@/../bindings/github.com/gastonlarap-a11y/app-finance/backend/diagnostics'

export function reportError(message: string, stack: string): Promise<void> {
  return DiagnosticsService.ReportError(message, stack)
}
