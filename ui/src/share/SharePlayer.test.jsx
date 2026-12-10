import { createRef, forwardRef, useImperativeHandle } from 'react'
import { render, screen, fireEvent, act } from '@testing-library/react'
import SharePlayer, { DOWNLOAD_FEEDBACK_MS } from './SharePlayer'

let playerProps
let renderCount
let setAudioVolume
let audio

vi.mock('navidrome-music-player', () => ({
  default: forwardRef(function MockPlayer(props, ref) {
    playerProps = props
    renderCount++
    useImperativeHandle(ref, () => ({ setAudioVolume, audio }))
    return <ul data-testid="player">{props.extendsContent}</ul>
  }),
}))

// jsdom resolves the sortablejs build that has no Swap plugin.
vi.mock('sortablejs', () => ({
  default: class {
    static mount() {}
    destroy() {}
  },
  Swap: class {},
}))

vi.mock('../config', () => ({
  default: { enableDownloads: true, defaultUIVolume: 50 },
  shareInfo: {
    id: 'share-1',
    downloadable: true,
    tracks: [{ id: 't1', title: 'One', artist: 'A', duration: 100 }],
  },
}))

vi.mock('../utils', () => ({
  shareDownloadUrl: (id) => `/share/d/${id}`,
  shareStreamUrl: (id) => `/share/s/${id}`,
  shareCoverUrl: (id) => `/share/img/${id}`,
}))

describe('SharePlayer', () => {
  let clickSpy

  beforeEach(() => {
    vi.useFakeTimers()
    localStorage.clear()
    playerProps = null
    renderCount = 0
    setAudioVolume = vi.fn()
    audio = document.createElement('audio')
    // Downloading for real would navigate the jsdom window.
    clickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => {})
  })

  afterEach(() => {
    vi.runOnlyPendingTimers()
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('sets the volume through the player, so the player keeps it after a pause', () => {
    render(<SharePlayer />)

    act(() => {
      playerProps.extendsContent.props.onVolumeChange(0.5)
    })

    expect(setAudioVolume).toHaveBeenCalledWith(0.5)
  })

  it('mutes the player audio element', () => {
    render(<SharePlayer />)

    act(() => {
      playerProps.extendsContent.props.onMutedChange(true)
    })

    expect(audio.muted).toBe(true)
  })

  const expectVolume = (volume) => {
    expect(playerProps.defaultVolume).toBe(volume)
    expect(screen.getByRole('slider')).toHaveAttribute(
      'aria-valuenow',
      String(volume),
    )
  }

  it.each([
    ['the server default on a first visit', null, 0.5],
    ['the saved volume', '0.3', 0.3],
    ['the server default when the saved volume is 0', '0', 0.5],
  ])('starts the player and the slider at %s', (_, saved, expected) => {
    if (saved) localStorage.setItem('shareVolume', saved)

    render(<SharePlayer />)

    expectVolume(expected)
  })

  it('restores the volume but not the mute after a reload', () => {
    const { unmount } = render(<SharePlayer />)
    fireEvent.keyDown(screen.getByRole('slider'), { key: 'PageDown' })
    fireEvent.click(screen.getByRole('button', { name: 'Mute' }))
    unmount()

    render(<SharePlayer />)

    expectVolume(0.4)
    expect(screen.getByRole('button', { name: 'Mute' })).toBeInTheDocument()
  })

  it('unmutes when the slider moves, even if the volume cannot be saved', () => {
    vi.spyOn(localStorage, 'setItem').mockImplementation(() => {
      throw new DOMException('full', 'QuotaExceededError')
    })
    render(<SharePlayer />)
    fireEvent.click(screen.getByRole('button', { name: 'Mute' }))

    fireEvent.keyDown(screen.getByRole('slider'), { key: 'End' })

    expect(audio.muted).toBe(false)
  })

  it('downloads via an anchor so the service worker does not intercept it', () => {
    render(<SharePlayer />)

    let anchor
    clickSpy.mockImplementation(function () {
      anchor = { href: this.href, download: this.download }
    })

    act(() => {
      playerProps.customDownloader()
    })

    expect(clickSpy).toHaveBeenCalledTimes(1)
    expect(anchor.href).toContain('/share/d/share-1')
    // Empty, so the server's Content-Disposition filename wins.
    expect(anchor.download).toBe('')
  })

  it('removes the anchor from the document after clicking', () => {
    render(<SharePlayer />)

    act(() => {
      playerProps.customDownloader()
    })

    expect(document.querySelectorAll('a[download]')).toHaveLength(0)
  })

  // The inert styling itself is driven by JSS function values, which jsdom does
  // not evaluate; it is verified in a browser. What is checked here is the
  // state machine feeding it -- that the component re-renders on download and
  // again when the window closes.
  it('re-renders when the feedback window opens and closes', () => {
    render(<SharePlayer />)

    const beforeDownload = renderCount
    act(() => {
      playerProps.customDownloader()
    })
    expect(renderCount).toBeGreaterThan(beforeDownload)

    const beforeExpiry = renderCount
    act(() => {
      vi.runAllTimers()
    })
    expect(renderCount).toBeGreaterThan(beforeExpiry)
  })

  it('restarts the feedback window on a repeat download', () => {
    render(<SharePlayer />)

    act(() => {
      playerProps.customDownloader()
    })
    const elapsedBeforeRepeat = Math.floor(DOWNLOAD_FEEDBACK_MS / 2)
    act(() => {
      vi.advanceTimersByTime(elapsedBeforeRepeat)
    })
    act(() => {
      playerProps.customDownloader()
    })

    // Past the first timer's deadline, which it would have fired at had the
    // repeat download not replaced it.
    const beforeOriginalDeadline = renderCount
    act(() => {
      vi.advanceTimersByTime(DOWNLOAD_FEEDBACK_MS - elapsedBeforeRepeat + 1)
    })
    expect(renderCount).toBe(beforeOriginalDeadline)

    act(() => {
      vi.runAllTimers()
    })
    expect(renderCount).toBeGreaterThan(beforeOriginalDeadline)
  })

  it('does not update state after unmount', () => {
    const { unmount } = render(<SharePlayer />)
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})

    act(() => {
      playerProps.customDownloader()
    })
    unmount()
    act(() => {
      vi.runAllTimers()
    })

    expect(errorSpy).not.toHaveBeenCalled()
  })
})

// SharePlayer depends on this internal player method. This test fails if a
// player upgrade removes or changes it.
describe('navidrome-music-player setAudioVolume', () => {
  let RealPlayer

  beforeEach(async () => {
    ;({ default: RealPlayer } = await vi.importActual(
      'navidrome-music-player/es/index.js',
    ))
    window.matchMedia ??= () => ({
      matches: true,
      addListener: () => {},
      removeListener: () => {},
    })
  })

  it('keeps the volume the player restores after a fade', () => {
    const ref = createRef()
    render(
      <RealPlayer
        ref={ref}
        audioLists={[{ name: 'One', musicSrc: '/s/1' }]}
        mobileMediaQuery=""
      />,
    )

    act(() => ref.current.setAudioVolume(0.5))

    expect(ref.current.state.soundValue).toBe(0.5)
    expect(ref.current.audio.volume).toBe(0.25)
  })
})
