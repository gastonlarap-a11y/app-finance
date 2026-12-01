// Mirror of backend/users/rename_test.go.
import { beforeEach, describe, expect, it } from 'vitest'
import { createTestDb } from '@/engine/testing/db'
import { createSession, createUsersService } from '@/engine/users/service'
import type { UsersServiceContract } from '@/services/contract'

let users: UsersServiceContract

beforeEach(async () => {
  const db = await createTestDb()
  users = createUsersService(db, createSession(db))
})

describe('RenameUser', () => {
  it('trims, saves and returns the whole profile', async () => {
    const camila = (await users.CreateUser('Camila')).data!
    const res = await users.RenameUser(camila.id, '  Cami  ')
    expect(res.error).toBeFalsy()
    expect(res.data).toMatchObject({ id: camila.id, name: 'Cami', createdAt: camila.createdAt })
    expect((await users.ListUsers()).find((u) => u.id === camila.id)?.name).toBe('Cami')
  })

  it('rejects an empty name, an unknown profile and one in the trash', async () => {
    const camila = (await users.CreateUser('Camila')).data!
    const trashed = (await users.CreateUser('Borrado')).data!
    expect((await users.DeleteUser(trashed.id)).error).toBeFalsy()

    expect((await users.RenameUser(camila.id, '   ')).error?.code).toBe('VALIDATION_ERROR')
    expect((await users.RenameUser(9999, 'X')).error?.code).toBe('NOT_FOUND')
    expect((await users.RenameUser(trashed.id, 'X')).error?.code).toBe('NOT_FOUND')
  })
})
