import { describe, it, expect, vi, beforeEach } from 'vitest'
import wrapperDataProvider from './wrapperDataProvider'

const { mockProvider, mockHttpClient } = vi.hoisted(() => ({
  mockProvider: {
    update: vi.fn(),
    create: vi.fn(),
    getOne: vi.fn(),
  },
  mockHttpClient: vi.fn(),
}))

vi.mock('ra-data-json-server', () => ({ default: () => mockProvider }))
vi.mock('./httpClient', () => ({ default: mockHttpClient }))

describe('wrapperDataProvider', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockProvider.update.mockResolvedValue({ data: { id: 'u1' } })
    mockProvider.create.mockResolvedValue({ data: { id: 'u1' } })
    mockHttpClient.mockResolvedValue({ json: [] })
  })

  describe('update user', () => {
    it('sets library associations when an admin edits a non-admin user', async () => {
      localStorage.setItem('role', 'admin')

      await wrapperDataProvider.update('user', {
        id: 'u1',
        data: { name: 'Sam', isAdmin: false, libraryIds: [1] },
      })

      expect(mockProvider.update).toHaveBeenCalledWith(
        'user',
        expect.objectContaining({ id: 'u1' }),
      )
      expect(mockHttpClient).toHaveBeenCalledWith('/api/user/u1/library', {
        method: 'PUT',
        body: JSON.stringify({ libraryIds: [1] }),
      })
    })

    it('does not call the admin-only library endpoint when a non-admin edits their own profile', async () => {
      localStorage.setItem('role', 'regular')

      await wrapperDataProvider.update('user', {
        id: 'u1',
        data: {
          name: 'Sam',
          isAdmin: false,
          libraryIds: [1],
          currentPassword: 'old',
          password: 'new',
        },
      })

      expect(mockProvider.update).toHaveBeenCalled()
      expect(mockHttpClient).not.toHaveBeenCalled()
    })

    it('does not set library associations when the edited user is an admin', async () => {
      localStorage.setItem('role', 'admin')

      await wrapperDataProvider.update('user', {
        id: 'u1',
        data: { name: 'Sam', isAdmin: true, libraryIds: [1] },
      })

      expect(mockProvider.update).toHaveBeenCalled()
      expect(mockHttpClient).not.toHaveBeenCalled()
    })

    it('strips libraryIds from the user update payload', async () => {
      localStorage.setItem('role', 'admin')

      await wrapperDataProvider.update('user', {
        id: 'u1',
        data: { name: 'Sam', isAdmin: false, libraryIds: [1] },
      })

      expect(mockProvider.update).toHaveBeenCalledWith(
        'user',
        expect.objectContaining({
          data: { name: 'Sam', isAdmin: false },
        }),
      )
    })
  })

  describe('subsonic token', () => {
    beforeEach(() => {
      localStorage.setItem('userId', 'u1')
      localStorage.setItem('subsonic-salt', 'a1b2c3')
      localStorage.setItem('subsonic-token', 'old-token')
    })

    const updateUser = (id, data) =>
      wrapperDataProvider.update('user', { id, data })
    const storedToken = () => localStorage.getItem('subsonic-token')

    it('follows a change of your own password', async () => {
      await updateUser('u1', { password: 'sésame' })
      // md5 of 'sésamea1b2c3' in UTF-8
      expect(storedToken()).toBe('4851b840740675942b89d25baf978abc')
    })

    it('follows the new password when only the library update fails', async () => {
      localStorage.setItem('role', 'admin')
      mockHttpClient.mockRejectedValue(new Error('Forbidden'))
      vi.spyOn(console, 'error').mockImplementation(() => {})

      await expect(
        updateUser('u1', {
          password: 'sésame',
          isAdmin: false,
          libraryIds: [1],
        }),
      ).rejects.toThrow('Forbidden')
      expect(storedToken()).toBe('4851b840740675942b89d25baf978abc')
    })

    it.each([
      ['another user gets a new password', 'u2', { password: 'sésame' }],
      ['your own password does not change', 'u1', { name: 'Sam' }],
    ])('stays the same when %s', async (_, id, data) => {
      await updateUser(id, data)
      expect(storedToken()).toBe('old-token')
    })

    it('stays the same when the server rejects the new password', async () => {
      mockProvider.update.mockRejectedValue(new Error('Bad Request'))
      await expect(updateUser('u1', { password: 'sésame' })).rejects.toThrow()
      expect(storedToken()).toBe('old-token')
    })
  })

  describe('create player', () => {
    it('returns the server record, never the plaintext API key', async () => {
      const data = { name: 'Phone', apiKey: 'nds_0123456789abcdefghijkl' }
      const saved = { id: 'p1', name: 'Phone', hasApiKey: true, userId: 'u1' }
      mockProvider.create.mockResolvedValue({ data: { ...data, id: 'p1' } })
      mockProvider.getOne.mockResolvedValue({ data: saved })

      const result = await wrapperDataProvider.create('player', { data })

      expect(mockProvider.create).toHaveBeenCalledWith('player', { data })
      expect(mockProvider.getOne).toHaveBeenCalledWith('player', { id: 'p1' })
      expect(result.data).toEqual(saved)
    })
  })

  describe('refreshMetadata', () => {
    it('posts to the album metadata refresh endpoint', () => {
      mockHttpClient.mockResolvedValue({ json: {} })
      wrapperDataProvider.refreshMetadata('album', 'al-1')
      expect(mockHttpClient).toHaveBeenCalledWith(
        expect.stringContaining('/metadata/al/al-1/refresh'),
        { method: 'POST' },
      )
    })

    it('posts to the artist metadata refresh endpoint', () => {
      mockHttpClient.mockResolvedValue({ json: {} })
      wrapperDataProvider.refreshMetadata('artist', 'ar-1')
      expect(mockHttpClient).toHaveBeenCalledWith(
        expect.stringContaining('/metadata/ar/ar-1/refresh'),
        { method: 'POST' },
      )
    })

    // react-admin rejects a custom method whose response has no `data` key, and the
    // endpoint answers 204 with no body.
    it('resolves to a react-admin shaped response', async () => {
      mockHttpClient.mockResolvedValue({
        status: 204,
        body: '',
        json: undefined,
      })
      await expect(
        wrapperDataProvider.refreshMetadata('album', 'al-1'),
      ).resolves.toEqual({ data: { id: 'al-1' } })
    })
  })

  describe('image upload', () => {
    it('posts the file as multipart form data under the image field', async () => {
      const file = new File(['img'], 'cover.png', { type: 'image/png' })

      await wrapperDataProvider.uploadImage('artist', 'ar-1', file)

      const [url, options] = mockHttpClient.mock.calls[0]
      expect(url).toBe('/api/artist/ar-1/image')
      expect(options.method).toBe('POST')
      expect(options.body).toBeInstanceOf(FormData)
      expect(options.body.get('image')).toBe(file)
    })
  })

  describe('playlist tracks', () => {
    it('fetches the tracks of a playlist', async () => {
      const tracks = [{ id: '1', mediaFileId: 'mf-1' }]
      mockHttpClient.mockResolvedValue({ json: tracks })

      const result = await wrapperDataProvider.getPlaylistTracks('pl-1')

      expect(mockHttpClient).toHaveBeenCalledWith('/api/playlist/pl-1/tracks')
      expect(result).toEqual({ data: tracks })
    })

    it('exports a playlist as M3U and returns the raw body', async () => {
      mockHttpClient.mockResolvedValue({ body: '#EXTM3U\n', json: undefined })

      const result = await wrapperDataProvider.exportPlaylist('pl-1')

      const [url, options] = mockHttpClient.mock.calls[0]
      expect(url).toBe('/api/playlist/pl-1/tracks')
      expect(options.headers.get('Accept')).toBe('audio/x-mpegurl')
      expect(result).toEqual({ data: '#EXTM3U\n' })
    })
  })

  describe('scrobbler links', () => {
    it('links ListenBrainz with the given token', async () => {
      mockHttpClient.mockResolvedValue({ json: { user: 'sam' } })

      const result = await wrapperDataProvider.linkListenBrainz('tok')

      expect(mockHttpClient).toHaveBeenCalledWith('/api/listenbrainz/link', {
        method: 'PUT',
        body: JSON.stringify({ token: 'tok' }),
      })
      expect(result).toEqual({ data: { user: 'sam' } })
    })
  })
})
