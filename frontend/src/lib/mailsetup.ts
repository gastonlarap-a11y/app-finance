// Pure helpers for Configuración › Correo e IA (desktop): the mail providers the guided setup
// knows, how to install each AI engine, and the texts of its states. Every URL and command here
// comes from the provider's or tool's official page (checked 2026-12-12); keep them that way.
import type { EngineStatus, MailState, MailSyncEvent, MailSyncSummary } from '@/services/contract'

// ---------- mail providers ----------

export type ProviderId = 'gmail' | 'icloud' | 'otro'

export interface SetupStep {
  text: string
  link?: { label: string; url: string }
}

export interface Provider {
  id: ProviderId
  label: string
  host: string // '' = the user types it
  passwordLabel: string
  steps: SetupStep[]
}

export const PROVIDERS: readonly Provider[] = [
  {
    id: 'gmail',
    label: 'Gmail',
    host: 'imap.gmail.com',
    passwordLabel: 'Contraseña de aplicación (16 letras)',
    steps: [
      {
        text: 'Activa la verificación en 2 pasos de tu cuenta de Google, si aún no la tienes.',
        link: { label: 'Abrir verificación en 2 pasos', url: 'https://myaccount.google.com/signinoptions/two-step-verification' },
      },
      {
        text: 'Crea una contraseña de aplicación con el nombre «App Finance» y cópiala: Google la muestra una sola vez.',
        link: { label: 'Crear contraseña de aplicación', url: 'https://myaccount.google.com/apppasswords' },
      },
      { text: 'Pégala abajo junto a tu correo. Si algún día cambias la clave de Google, crea otra: la anterior deja de servir.' },
    ],
  },
  {
    id: 'icloud',
    label: 'iCloud',
    host: 'imap.mail.me.com',
    passwordLabel: 'Contraseña específica para apps',
    steps: [
      {
        text: 'En tu cuenta de Apple, en la parte de inicio de sesión y seguridad, genera una contraseña específica para apps (requiere la autenticación de dos factores).',
        link: { label: 'Abrir cuenta de Apple', url: 'https://account.apple.com' },
      },
      { text: 'Pégala abajo junto a tu correo de iCloud. Cambiar la contraseña de Apple las anula: tendrás que crear otra.' },
    ],
  },
  {
    id: 'otro',
    label: 'Otro',
    host: '',
    passwordLabel: 'Contraseña (de aplicación, si tu proveedor la ofrece)',
    steps: [
      {
        text: 'Necesitas el servidor IMAP de tu proveedor (puerto 993, con SSL) y, si lo exige, una contraseña de aplicación. Outlook y Hotmail no sirven: solo aceptan otro tipo de inicio de sesión.',
      },
    ],
  },
]

export function providerOf(host: string): Provider {
  const h = host.trim().toLowerCase()
  if (h === '' || h === 'imap.gmail.com') return PROVIDERS[0]!
  return PROVIDERS.find((p) => p.host !== '' && p.host === h) ?? PROVIDERS[2]!
}

// ---------- AI engines ----------

export type Platform = 'mac' | 'windows'

export interface EngineGuide {
  need: string // what the person must already have
  url: string // the official install page
  install: Partial<Record<Platform, string>> // the official one-line installer
  signIn: string
  model?: string // Ollama: the command that downloads a model
}

export const ENGINE_GUIDES: Readonly<Record<string, EngineGuide>> = {
  claude: {
    need: 'Un plan Pro o Max de Claude (el plan gratis no incluye Claude Code).',
    url: 'https://code.claude.com/docs/en/setup',
    install: { mac: 'curl -fsSL https://claude.ai/install.sh | bash', windows: 'irm https://claude.ai/install.ps1 | iex' },
    signIn: 'Después escribe «claude» en la terminal y sigue el inicio de sesión en el navegador.',
  },
  codex: {
    need: 'Una cuenta de ChatGPT con Codex incluido.',
    url: 'https://learn.chatgpt.com/docs/codex/cli',
    install: { mac: 'curl -fsSL https://chatgpt.com/codex/install.sh | sh' },
    signIn: 'Después escribe «codex» en la terminal y elige «Sign in with ChatGPT».',
  },
  gemini: {
    need: 'Una cuenta personal de Google (Antigravity tiene un nivel sin costo).',
    url: 'https://antigravity.google/docs/cli/getting-started',
    install: {
      mac: 'curl -fsSL https://antigravity.google/cli/install.sh | bash',
      windows: 'irm https://antigravity.google/cli/install.ps1 | iex',
    },
    signIn: 'Después escribe «agy» en la terminal y elige «Google OAuth» con tu cuenta personal.',
  },
  ollama: {
    need: 'No necesitas ninguna cuenta: es gratis y los correos nunca salen de tu computador (pide espacio en disco y memoria).',
    url: 'https://ollama.com/download',
    install: { mac: 'curl -fsSL https://ollama.com/install.sh | sh', windows: 'irm https://ollama.com/install.ps1 | iex' },
    signIn: 'Abre la app Ollama (deja su servidor funcionando) y descarga un modelo:',
    model: 'ollama pull gemma4:e4b',
  },
}

export function currentPlatform(): Platform {
  return typeof navigator !== 'undefined' && /win/i.test(navigator.userAgent) ? 'windows' : 'mac'
}

export type StateTone = 'positive' | 'neutral' | 'caution'

export function engineState(st: EngineStatus): { text: string; tone: StateTone } {
  switch (st.state) {
    case 'ready':
      return { text: 'Lista', tone: 'positive' }
    case 'signed_out':
      return { text: 'Falta iniciar sesión', tone: 'caution' }
    case 'server_down':
      return { text: 'Ollama no está abierto', tone: 'caution' }
    case 'no_model':
      return { text: 'Falta descargar un modelo', tone: 'caution' }
    default:
      return { text: 'No instalada', tone: 'neutral' }
  }
}

const KIND_TEXT: Readonly<Record<string, string>> = {
  not_installed: 'no está instalada',
  signed_out: 'falta iniciar sesión',
  usage_limit: 'llegó al límite de uso de tu plan; vuelve a intentar más tarde',
  no_model: 'no tiene un modelo descargado',
  server_down: 'Ollama no está abierto',
  timeout: 'tardó demasiado en responder',
  no_output: 'respondió sin el resultado pedido',
  failed: 'falló al leer el correo',
}

export const errorKindText = (kind: string): string => KIND_TEXT[kind] ?? KIND_TEXT.failed!

export function engineLabel(id: string, engines: readonly EngineStatus[]): string {
  if (id === '' || id === 'auto') return 'Automático'
  return engines.find((e) => e.id === id)?.label ?? id
}

// ---------- reads ----------

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

// summaryParts lists what a read did, leaving out what did not happen.
export function summaryParts(s: MailSyncSummary): string[] {
  const parts: string[] = []
  if (s.confirmed > 0) parts.push(plural(s.confirmed, 'gasto agregado', 'gastos agregados'))
  if (s.merged > 0) parts.push(plural(s.merged, 'gasto completado', 'gastos completados'))
  if (s.pending > 0) parts.push(plural(s.pending, 'por revisar', 'por revisar'))
  if (s.unreadable > 0) parts.push(plural(s.unreadable, 'correo ilegible', 'correos ilegibles'))
  return parts
}

// lastReadText: "Revisado el 12-12-26 10:20 con Claude · 3 gastos agregados · 1 por revisar".
// Orders without an amount (a store's «Compraste…») are named here but never toasted: the
// payment's own email or the statement brings them.
export function lastReadText(st: MailState, engines: readonly EngineStatus[]): string {
  if (!st.lastSyncedAt) return st.syncing ? 'Revisando el correo por primera vez…' : 'Aún no se ha revisado.'
  const when = new Date(st.lastSyncedAt).toLocaleString('es-CL', { dateStyle: 'short', timeStyle: 'short' })
  const parts = summaryParts(st.last)
  if (st.last.noAmount > 0) parts.push(plural(st.last.noAmount, 'pedido sin monto (llega con su pago)', 'pedidos sin monto (llegan con su pago)'))
  const head = `Revisado el ${when}${st.lastEngine ? ` con ${engineLabel(st.lastEngine, engines)}` : ''}`
  return [head, ...(parts.length > 0 ? parts : ['sin compras nuevas'])].join(' · ')
}

// nextReadText says where the next read starts: the start date only matters for the first one;
// after it, only the emails that arrive later are read.
export function nextReadText(st: MailState): string {
  if (!st.lastSyncedAt) return `La primera revisión lee desde el ${dayText(st.startDate)}.`
  return 'La próxima revisión lee solo los correos que lleguen después de esta.'
}

// dayText: "2026-11-01" → "01-11-2026", the calendar day as written (no time zone shift).
export function dayText(iso: string): string {
  const [y, m, d] = iso.split('-')
  return y && m && d ? `${d}-${m}-${y}` : iso
}

// syncToast is the notice shown when a read ends; null = nothing worth interrupting for.
export function syncToast(ev: MailSyncEvent): { text: string; tone: 'success' | 'error' } | null {
  if (ev.error) return { text: `No se pudo revisar el correo: ${ev.error}`, tone: 'error' }
  const parts = ev.summary ? summaryParts(ev.summary) : []
  if (parts.length === 0) return null
  return { text: `Correo revisado: ${parts.join(', ')}.`, tone: 'success' }
}
