import { beforeEach, describe, expect, it, vi } from 'vitest'
import { page, userEvent } from 'vitest/browser'
import { render } from 'vitest-browser-react'
import type { User } from '@/services/contract'
import { ProfilesSettings } from './ProfilesSettings'

const state = vi.hoisted(() => ({
  users: [] as User[],
  renamed: [] as [number, string][],
}))

vi.mock('@/services/users', () => ({
  UsersService: {
    ActiveUser: () => Promise.resolve({ data: state.users[0] }),
    ListUsers: () => Promise.resolve(state.users),
    RenameUser: (id: number, name: string) => {
      state.renamed.push([id, name])
      state.users = state.users.map((u) => (u.id === id ? { ...u, name } : u))
      return Promise.resolve({ data: state.users.find((u) => u.id === id) })
    },
  },
}))

beforeEach(() => {
  state.users = [
    { id: 1, name: 'Gastón', createdAt: '2026-06-30T00:00:00Z' },
    { id: 2, name: 'Camila', createdAt: '2026-07-01T00:00:00Z' },
  ]
  state.renamed = []
})

describe('ProfilesSettings', () => {
  it('renames a profile from its pencil button', async () => {
    await render(<ProfilesSettings />)
    await page.getByRole('button', { name: 'Renombrar el perfil Camila' }).click()
    const field = page.getByRole('textbox', { name: 'Nuevo nombre' })
    await expect.element(field).toHaveValue('Camila')
    await userEvent.fill(field, '  Cami ')
    await page.getByRole('button', { name: 'Renombrar', exact: true }).click()

    await expect.element(page.getByRole('dialog')).not.toBeInTheDocument()
    expect(state.renamed).toEqual([[2, 'Cami']])
    await expect.element(page.getByText('Cami', { exact: true })).toBeVisible()
  })
})
