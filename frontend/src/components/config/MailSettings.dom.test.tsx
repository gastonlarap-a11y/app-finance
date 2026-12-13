import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page, userEvent } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { EngineStatus, MailAccountInput, MailState } from '@/services/contract'
import { MailSettings } from './MailSettings'

const blankSummary = { messages: 0, skipped: 0, read: 0, purchases: 0, unreadable: 0, noAmount: 0, confirmed: 0, merged: 0, pending: 0, duplicates: 0, reconciled: 0 }

const notConfigured: MailState = {
  configured: false, hasPassword: false, host: '', port: 0, username: '', folder: '', startDate: '', autoSync: false,
  readAll: false, reviewAll: false, extra: '', engine: 'auto', model: '', notes: '', localOnly: false, fallback: true, syncing: false,
  lastSyncedAt: null, lastError: '', lastEngine: '', last: blankSummary,
}

const engine = (id: string, label: string, state: string): EngineStatus => ({
  id, label, state, version: state === 'ready' ? '1.0.0' : '', path: '', detail: '', models: null, local: id === 'ollama',
})

const st = vi.hoisted(() => ({
  mail: null as unknown as MailState,
  engines: [] as EngineStatus[],
  saved: [] as MailAccountInput[],
  calls: [] as string[],
  opened: [] as string[],
}))

vi.mock('@/services/settings', () => ({
  SettingsService: {
    OpenFolder: (which: string) => {
      st.calls.push(`carpeta:${which}`)
      return Promise.resolve({})
    },
  },
}))

vi.mock('@/services/mailsync', () => ({
  MAIL_AVAILABLE: true,
  MailSyncService: {
    GetMailState: () => Promise.resolve({ data: st.mail }),
    ListAIEngines: () => Promise.resolve({ data: st.engines }),
    SaveMailAccount: (input: MailAccountInput) => {
      st.saved.push(input)
      st.mail = { ...st.mail, configured: true, hasPassword: true, host: input.host, username: input.username, startDate: input.startDate }
      return Promise.resolve({})
    },
    TestMailConnection: () => {
      st.calls.push('test')
      return Promise.resolve({})
    },
    ResyncMailFrom: (since: string) => {
      st.calls.push(`resync:${since}`)
      return Promise.resolve({})
    },
    SyncNow: () => {
      st.calls.push('sync')
      return Promise.resolve({})
    },
    DisconnectMail: () => Promise.resolve({}),
    TestAIEngine: (id: string) => {
      st.calls.push(`probar:${id}`)
      return Promise.resolve({
        data: { engine: id, millis: 2400, purchase: true, amount: '23990', merchant: 'FARMACIA DEL BARRIO', date: '2026-12-10', category: 'Salud', correct: true },
      })
    },
  },
  openExternal: (url: string) => {
    st.opened.push(url)
    return Promise.resolve()
  },
}))

beforeEach(() => {
  st.mail = { ...notConfigured }
  st.engines = [engine('claude', 'Claude', 'ready'), engine('codex', 'Codex (ChatGPT)', 'not_installed'), engine('ollama', 'IA local (Ollama)', 'no_model')]
  st.saved = []
  st.calls = []
  st.opened = []
})

describe('MailSettings', () => {
  it('guides the Gmail app password and connects the mailbox', async () => {
    await render(<MailSettings />)
    await page.getByRole('button', { name: 'Crear contraseña de aplicación' }).click()
    expect(st.opened).toEqual(['https://myaccount.google.com/apppasswords'])

    await userEvent.fill(page.getByRole('textbox', { name: 'Tu correo' }), 'persona@example.com')
    await userEvent.fill(page.getByLabelText('Contraseña de aplicación (16 letras)'), 'abcd efgh ijkl mnop')
    await page.getByRole('button', { name: 'Conectar correo' }).click()

    await expect.poll(() => st.calls).toEqual(['test'])
    expect(st.saved).toHaveLength(1)
    expect(st.saved[0]).toMatchObject({
      host: 'imap.gmail.com', username: 'persona@example.com', password: 'abcd efgh ijkl mnop', engine: 'auto', fallback: true, autoSync: true, reviewAll: false,
    })
  })

  it('shows each AI engine, tests a ready one and explains how to set up the rest', async () => {
    await render(<MailSettings />)
    await expect.element(page.getByText('Lista', { exact: true })).toBeVisible()
    await expect.element(page.getByText('No instalada', { exact: true })).toBeVisible()
    await expect.element(page.getByText('Falta descargar un modelo')).toBeVisible()

    await page.getByRole('button', { name: 'Probar' }).click()
    await expect.element(page.getByText(/Leyó bien el correo de ejemplo en 2\.4 s/)).toBeVisible()
    expect(st.calls).toEqual(['probar:claude'])

    await page.getByText('Cómo dejarla lista').first().click()
    await expect.element(page.getByText('curl -fsSL https://chatgpt.com/codex/install.sh | sh')).toBeVisible()
  })

  it('picks a model for the chosen AI and keeps the person\'s hints', async () => {
    st.mail = { ...notConfigured, configured: true, hasPassword: true, host: 'imap.gmail.com', username: 'persona@example.com', startDate: '2026-12-01' }
    st.engines = [{ ...engine('claude', 'Claude', 'ready'), models: ['sonnet', 'opus', 'fable'] }, engine('ollama', 'IA local (Ollama)', 'no_model')]
    await render(<MailSettings />)
    await expect.element(page.getByRole('combobox', { name: /^Usar/ })).toBeVisible()
    await expect.element(page.getByRole('combobox', { name: /^Modelo/ })).not.toBeInTheDocument() // Automático: each engine's default

    await page.getByRole('combobox', { name: /^Usar/ }).selectOptions('claude')
    await page.getByRole('combobox', { name: /^Modelo/ }).selectOptions('opus')
    await userEvent.fill(page.getByLabelText('Indicaciones para la IA (opcional)'), 'Las transferencias a personas no son compras.')
    await page.getByRole('button', { name: 'Guardar cambios' }).click()

    await expect.poll(() => st.saved).toHaveLength(1)
    expect(st.saved[0]).toMatchObject({ engine: 'claude', model: 'opus', notes: 'Las transferencias a personas no son compras.' })
  })

  it('reads a connected mailbox on demand', async () => {
    st.mail = { ...notConfigured, configured: true, hasPassword: true, host: 'imap.gmail.com', username: 'persona@example.com', startDate: '2026-12-01', autoSync: true }
    await render(<MailSettings />)
    await expect.element(page.getByText('persona@example.com')).toBeVisible()
    await expect.element(page.getByText('Aún no se ha revisado.')).toBeVisible()
    await page.getByRole('button', { name: 'Revisar ahora' }).click()
    await expect.poll(() => st.calls).toEqual(['sync'])
    await page.getByRole('button', { name: 'Abrir carpeta de ajustes' }).click()
    await expect.poll(() => st.calls).toEqual(['sync', 'carpeta:correo'])
  })

  it('reads again from a chosen date, and hides the first-read date once connected', async () => {
    st.mail = {
      ...notConfigured, configured: true, hasPassword: true, host: 'imap.gmail.com', username: 'persona@example.com', startDate: '2026-12-01',
      lastSyncedAt: '2026-12-12T13:20:00Z',
    }
    await render(<MailSettings />)
    await expect.element(page.getByText('La próxima revisión lee solo los correos que lleguen después de esta.')).toBeVisible()
    await expect.element(page.getByLabelText('Leer correos desde')).not.toBeInTheDocument()

    await page.getByRole('button', { name: 'Volver a leer desde…' }).click()
    await userEvent.fill(page.getByLabelText('Volver a leer desde'), '2026-11-01')
    await page.getByRole('button', { name: 'Volver a leer', exact: true }).click()
    await expect.poll(() => st.calls).toEqual(['resync:2026-11-01', 'sync'])
  })
})
