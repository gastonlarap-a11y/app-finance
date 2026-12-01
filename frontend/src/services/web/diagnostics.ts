// Web-build stand-in for '@/services/diagnostics': there is no Go log on the
// iPad, so frontend errors only go to the console (visible via Safari Web Inspector).
export async function reportError(message: string, stack: string): Promise<void> {
  console.error('frontend error:', message, stack)
  return Promise.resolve()
}
