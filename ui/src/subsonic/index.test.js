import { vi } from 'vitest'
import config from '../config'
import subsonic from './index'
import { httpClient } from '../dataProvider'

vi.mock('../dataProvider', () => ({
  httpClient: vi.fn(),
  clientUniqueId: 'test-client-id',
  clientUniqueIdHeader: 'X-ND-Client-Unique-Id',
}))

const storedCredentials = {
  username: 'testuser',
  'subsonic-token': 'testtoken',
  'subsonic-salt': 'testsalt',
}

beforeEach(() => {
  Object.defineProperty(window, 'localStorage', {
    value: { getItem: vi.fn((key) => storedCredentials[key] || null) },
  })
})

describe('getCoverArtUrl', () => {
  beforeEach(() => {
    // Mock window.location
    delete window.location
    window.location = { href: 'http://localhost:3000/app' }
  })

  it('should return playlist cover art URL for records with sync property', () => {
    const playlistRecord = {
      id: 'playlist-123',
      sync: true,
      updatedAt: '2023-01-01T00:00:00Z',
    }

    const url = subsonic.getCoverArtUrl(
      playlistRecord,
      config.uiCoverArtSize,
      true,
    )

    expect(url).toContain('pl-playlist-123')
    expect(url).toContain('size=600')
    expect(url).toContain('square=true')
    expect(url).toContain('_=2023-01-01T00%3A00%3A00Z')
  })

  it('should add timestamp for playlists without updatedAt', () => {
    const playlistRecord = {
      id: 'playlist-123',
      sync: true,
    }

    const url = subsonic.getCoverArtUrl(
      playlistRecord,
      config.uiCoverArtSize,
      true,
    )

    expect(url).toContain('pl-playlist-123')
    expect(url).toContain('size=600')
    expect(url).toContain('square=true')
    expect(url).not.toContain('_=')
  })

  it('should return album cover art URL for records with albumArtist', () => {
    const albumRecord = {
      id: 'album-123',
      albumArtist: 'Test Artist',
      updatedAt: '2023-01-01T00:00:00Z',
    }

    const url = subsonic.getCoverArtUrl(
      albumRecord,
      config.uiCoverArtSize,
      true,
    )

    expect(url).toContain('al-album-123')
    expect(url).toContain('size=600')
    expect(url).toContain('square=true')
  })

  it('should return media file cover art URL for records with album', () => {
    const songRecord = {
      id: 'song-123',
      album: 'Test Album',
      updatedAt: '2023-01-01T00:00:00Z',
    }

    const url = subsonic.getCoverArtUrl(songRecord, config.uiCoverArtSize, true)

    expect(url).toContain('mf-song-123')
    expect(url).toContain('size=600')
    expect(url).toContain('square=true')
  })

  it('should return artist cover art URL for other records', () => {
    const artistRecord = {
      id: 'artist-123',
      updatedAt: '2023-01-01T00:00:00Z',
    }

    const url = subsonic.getCoverArtUrl(
      artistRecord,
      config.uiCoverArtSize,
      true,
    )

    expect(url).toContain('ar-artist-123')
    expect(url).toContain('size=600')
    expect(url).toContain('square=true')
  })

  it('appends the content hash to the artwork id', () => {
    const url = subsonic.getCoverArtUrl({
      id: 'album-123',
      albumArtist: 'AA',
      imageHash: '0123456789abcdef',
    })
    expect(url).toContain('al-album-123_0123456789abcdef')
  })

  it('drops the updatedAt buster once the url is hash-versioned', () => {
    const url = subsonic.getCoverArtUrl({
      id: 'album-123',
      albumArtist: 'AA',
      updatedAt: '2023-01-01T00:00:00Z',
      imageHash: '0123456789abcdef',
    })
    expect(url).toContain('al-album-123_0123456789abcdef')
    expect(url).not.toContain('_=')
  })

  it('keeps the updatedAt buster while artwork is unresolved', () => {
    const url = subsonic.getCoverArtUrl({
      id: 'album-123',
      albumArtist: 'AA',
      updatedAt: '2023-01-01T00:00:00Z',
    })
    expect(url).toContain('al-album-123')
    expect(url).toContain('_=')
  })

  it('still builds a url for known-absent artwork so the server placeholder renders', () => {
    // Returning '' here made <img src=undefined> render as a broken icon; the server serves a
    // proper placeholder for absent art, so the client must still request it.
    const url = subsonic.getCoverArtUrl({
      id: 'album-123',
      albumArtist: 'AA',
      imageAbsent: true,
    })
    expect(url).toContain('al-album-123')
  })
})

describe('getDiscCoverArtUrl', () => {
  it('should construct URL with dc-albumId:discNumber format, size, and cache param', () => {
    const url = subsonic.getDiscCoverArtUrl(
      'album-123',
      2,
      '2023-01-01T00:00:00Z',
      48,
    )

    expect(url).toContain('getCoverArt')
    expect(url).toContain('id=dc-album-123%3A2')
    expect(url).toContain('size=48')
    expect(url).toContain('_=2023-01-01T00%3A00%3A00Z')
  })

  it('should handle missing updatedAt', () => {
    const url = subsonic.getDiscCoverArtUrl('album-123', 1, undefined, 48)

    expect(url).toContain('id=dc-album-123%3A1')
    expect(url).toContain('size=48')
    expect(url).not.toContain('_=')
  })

  it('should handle missing size', () => {
    const url = subsonic.getDiscCoverArtUrl(
      'album-123',
      1,
      '2023-01-01T00:00:00Z',
    )

    expect(url).toContain('id=dc-album-123%3A1')
    expect(url).toContain('_=2023-01-01T00%3A00%3A00Z')
    expect(url).not.toContain('size=')
  })
})

describe('getAvatarUrl', () => {
  it('should include username parameter', () => {
    const url = subsonic.getAvatarUrl('john')
    expect(url).toContain('getAvatar')
    expect(url).toContain('username=john')
  })
})

describe('getTranscodeDecision', () => {
  const profile = {
    name: 'NavidromeUI',
    directPlayProfiles: [{ containers: ['mp3'], audioCodecs: ['mp3'] }],
  }
  const decision = { canDirectPlay: true, transcodeParams: 'jwt-token' }

  beforeEach(() => {
    httpClient.mockReset()
    httpClient.mockResolvedValue({
      json: {
        'subsonic-response': { status: 'ok', transcodeDecision: decision },
      },
    })
  })

  it('posts the browser profile to getTranscodeDecision for the song', async () => {
    await subsonic.getTranscodeDecision('song-1', profile)

    expect(httpClient).toHaveBeenCalledTimes(1)
    const [url, options] = httpClient.mock.calls[0]
    expect(url).toMatch(/^\/rest\/getTranscodeDecision\?/)
    expect(url).toContain('mediaId=song-1')
    expect(url).toContain('mediaType=song')
    expect(options.method).toBe('POST')
    expect(JSON.parse(options.body)).toEqual(profile)
  })

  it('returns the transcodeDecision from the subsonic response', async () => {
    await expect(
      subsonic.getTranscodeDecision('song-1', profile),
    ).resolves.toEqual(decision)
  })

  it('throws with the subsonic error code and message on a failed response', async () => {
    httpClient.mockResolvedValue({
      json: {
        'subsonic-response': {
          status: 'failed',
          error: { code: 70, message: 'not found' },
        },
      },
    })

    await expect(
      subsonic.getTranscodeDecision('song-1', profile),
    ).rejects.toThrow('getTranscodeDecision error: 70 not found')
  })
})

describe('podcast API URL builders', () => {
  beforeEach(() => {
    const localStorageMock = {
      getItem: vi.fn((key) => {
        const values = {
          username: 'testuser',
          'subsonic-token': 'testtoken',
          'subsonic-salt': 'testsalt',
        }
        return values[key] || null
      }),
    }
    Object.defineProperty(window, 'localStorage', { value: localStorageMock })
  })

  it('getPodcasts includes includeEpisodes param', () => {
    const result = subsonic.url('getPodcasts', null, { includeEpisodes: true })
    expect(result).toContain('getPodcasts')
    expect(result).toContain('includeEpisodes=true')
  })

  it('getPodcasts includes id when provided', () => {
    const result = subsonic.url('getPodcasts', 'ch-1', {
      includeEpisodes: true,
    })
    expect(result).toContain('id=ch-1')
  })

  it('getNewestPodcasts includes count', () => {
    const result = subsonic.url('getNewestPodcasts', null, { count: 5 })
    expect(result).toContain('getNewestPodcasts')
    expect(result).toContain('count=5')
  })

  it('createPodcastChannel includes url param', () => {
    const feedUrl = 'https://example.com/feed.xml'
    const result = subsonic.url('createPodcastChannel', null, { url: feedUrl })
    expect(result).toContain('createPodcastChannel')
    expect(result).toContain(encodeURIComponent(feedUrl))
  })

  it('deletePodcastChannel includes id', () => {
    const result = subsonic.url('deletePodcastChannel', 'ch-1')
    expect(result).toContain('deletePodcastChannel')
    expect(result).toContain('id=ch-1')
  })

  it('deletePodcastEpisode includes id', () => {
    const result = subsonic.url('deletePodcastEpisode', 'ep-1')
    expect(result).toContain('deletePodcastEpisode')
    expect(result).toContain('id=ep-1')
  })

  it('downloadPodcastEpisode includes id', () => {
    const result = subsonic.url('downloadPodcastEpisode', 'ep-1')
    expect(result).toContain('downloadPodcastEpisode')
    expect(result).toContain('id=ep-1')
  })
})
