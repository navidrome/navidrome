import { describe, it, expect, vi, beforeEach } from 'vitest'
import { reloadStaleSource } from './reloadStaleSource'

describe('reloadStaleSource', () => {
  const streamUrl = (token) => `/rest/stream?u=jane&t=${token}&s=salt&id=song-1`

  const makeAudio = (src, error = { code: 2 }) => {
    const audio = document.createElement('audio')
    Object.defineProperty(audio, 'error', { value: error })
    audio.setAttribute('src', src)
    audio.currentTime = 42
    audio.play = vi.fn().mockResolvedValue()
    return audio
  }

  beforeEach(() => {
    localStorage.setItem('subsonic-token', 'new-token')
    localStorage.setItem('subsonic-salt', 'salt')
  })

  it('continues the song at the same position with the current token', () => {
    const audio = makeAudio(streamUrl('old-token'))
    // Browsers go back to the start when the source changes
    vi.spyOn(audio, 'src', 'set').mockImplementation((src) => {
      audio.setAttribute('src', src)
      audio.currentTime = 0
    })

    reloadStaleSource(audio, true)

    expect(audio.getAttribute('src')).toBe(streamUrl('new-token'))
    expect(audio.currentTime).toBe(42)
    expect(audio.play).toHaveBeenCalled()
  })

  it.each([
    ['the token is already the current one', streamUrl('new-token')],
    ['it is a radio stream', 'https://radio.example.com/live?t=radio-token'],
    ['the audio has no error', streamUrl('old-token'), null],
  ])('does not load the source again when %s', (_, src, error) => {
    const audio = makeAudio(src, error)
    reloadStaleSource(audio, true)
    expect(audio.getAttribute('src')).toBe(src)
    expect(audio.play).not.toHaveBeenCalled()
  })
})
