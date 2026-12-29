import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { fetchUtils } from 'react-admin'
import httpClient from './httpClient'
import authProvider from '../authProvider'
import config from '../config'

vi.mock('../config', () => ({ default: { baseURL: '', firstTime: true } }))

const makeToken = (uid) => {
  const header = btoa(JSON.stringify({ alg: 'HS256', typ: 'JWT' }))
  const payload = btoa(JSON.stringify({ uid }))
  return `${header}.${payload}.sig`
}

describe('httpClient', () => {
  beforeEach(() => {
    localStorage.clear()
    config.firstTime = true
    vi.restoreAllMocks()
  })

  afterEach(() => {
    localStorage.clear()
  })

  it('stores renewed token when user is authenticated', async () => {
    const renewedToken = makeToken('user-1')
    localStorage.setItem('is-authenticated', 'true')
    localStorage.setItem('token', 'old-token')
    localStorage.setItem('userId', 'user-1')

    vi.spyOn(fetchUtils, 'fetchJson').mockResolvedValue({
      headers: new Headers({ 'X-ND-Authorization': renewedToken }),
      json: {},
    })

    await httpClient('/api/playlist')

    expect(localStorage.getItem('token')).toBe(renewedToken)
    expect(localStorage.getItem('userId')).toBe('user-1')
    expect(config.firstTime).toBe(false)
  })

  it('ignores renewed token when logout happened while request was in flight', async () => {
    const renewedToken = makeToken('user-1')
    localStorage.setItem('is-authenticated', 'true')
    localStorage.setItem('token', 'initial-token')
    localStorage.setItem('userId', 'user-1')

    let resolveRequest
    vi.spyOn(fetchUtils, 'fetchJson').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveRequest = resolve
        }),
    )

    const pending = httpClient('/api/playlist')
    await authProvider.logout()

    resolveRequest({
      headers: new Headers({ 'X-ND-Authorization': renewedToken }),
      json: {},
    })
    await pending

    expect(localStorage.getItem('is-authenticated')).toBeNull()
    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem('userId')).toBeNull()
  })

  it('ignores renewed token from a previous user after switching accounts', async () => {
    const staleUserAToken = makeToken('user-a')
    localStorage.setItem('is-authenticated', 'true')
    localStorage.setItem('token', 'user-a-token')
    localStorage.setItem('userId', 'user-a')

    let resolveRequest
    vi.spyOn(fetchUtils, 'fetchJson').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveRequest = resolve
        }),
    )

    const pending = httpClient('/api/playlist')
    await authProvider.logout()
    localStorage.setItem('is-authenticated', 'true')
    localStorage.setItem('token', 'user-b-token')
    localStorage.setItem('userId', 'user-b')

    resolveRequest({
      headers: new Headers({ 'X-ND-Authorization': staleUserAToken }),
      json: {},
    })
    await pending

    expect(localStorage.getItem('token')).toBe('user-b-token')
    expect(localStorage.getItem('userId')).toBe('user-b')
  })
})
