import { describe, it, expect, vi, beforeEach } from 'vitest'
import httpClient from './httpClient'

const { mockFetchJson } = vi.hoisted(() => ({ mockFetchJson: vi.fn() }))

vi.mock('react-admin', () => ({
  fetchUtils: { fetchJson: mockFetchJson },
}))
vi.mock('../utils', () => ({ baseUrl: (url) => url }))
vi.mock('../config', () => ({ default: {} }))

const authorizedHeader = 'X-ND-Authorization'

const makeToken = (uid) =>
  [
    btoa(JSON.stringify({ alg: 'HS256', typ: 'JWT' })),
    btoa(JSON.stringify({ uid })),
    'signature',
  ].join('.')

const responseWithRenewedToken = (uid) => ({
  headers: {
    get: (name) => (name === authorizedHeader ? makeToken(uid) : null),
  },
  json: {},
})

describe('httpClient token renewal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
  })

  it('stores the renewed token while the session is authenticated', async () => {
    localStorage.setItem('is-authenticated', 'true')
    localStorage.setItem('token', makeToken('old-user'))
    mockFetchJson.mockResolvedValue(responseWithRenewedToken('user-1'))

    await httpClient('/api/playlist')

    expect(localStorage.getItem('token')).toBe(makeToken('user-1'))
    expect(localStorage.getItem('userId')).toBe('user-1')
  })

  it('ignores the renewed token of a request that finished after logout', async () => {
    localStorage.setItem('is-authenticated', 'true')
    localStorage.setItem('token', makeToken('old-user'))
    let resolveResponse
    mockFetchJson.mockReturnValue(
      new Promise((resolve) => {
        resolveResponse = resolve
      }),
    )

    // A request is in flight when the user logs out.
    const pending = httpClient('/api/playlist')
    localStorage.clear()

    resolveResponse(responseWithRenewedToken('user-1'))
    await pending

    expect(localStorage.getItem('token')).toBeNull()
    expect(localStorage.getItem('userId')).toBeNull()
  })
})
