import { describe, test, expect, beforeEach, afterEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { RecordContextProvider } from 'react-admin'
import { useMediaQuery } from '@material-ui/core'
import { createTheme, ThemeProvider } from '@material-ui/core/styles'
import config from '../config'
import AlbumDetails, { Details } from './AlbumDetails'

vi.mock('../subsonic', () => ({
  default: {
    getAlbumInfo: () =>
      Promise.resolve({
        json: { 'subsonic-response': { status: 'ok', albumInfo: {} } },
      }),
    getCoverArtUrl: () => '',
  },
}))

vi.mock('react-admin', async () => {
  const actual = await vi.importActual('react-admin')
  return {
    ...actual,
    useDataProvider: () => ({ getOne: vi.fn() }),
    useNotify: () => vi.fn(),
    useRefresh: () => vi.fn(),
  }
})

// Mock useMediaQuery
vi.mock('@material-ui/core', async () => {
  const actual = await import('@material-ui/core')
  return {
    ...actual,
    useMediaQuery: vi.fn(),
  }
})

// Mock formatFullDate to return deterministic results
vi.mock('../utils', async () => {
  const actual = await import('../utils')
  return {
    ...actual,
    formatFullDate: (date) => {
      if (!date) return ''
      // Use en-CA locale for consistent test results
      return new Date(date).toLocaleDateString('en-CA', {
        year: 'numeric',
        month: 'short',
        day: 'numeric',
        timeZone: 'UTC',
      })
    },
  }
})

const dateCases = {
  'just year range': { year: 2020 },
  date: { date: '2020-05-01' },
  originalDate: { originalDate: '2018-03-15' },
  'date and originalDate': { date: '2020-05-01', originalDate: '2018-03-15' },
  releaseDate: { releaseDate: '2020-06-15' },
  'all date fields': {
    date: '2020-05-01',
    originalDate: '2018-03-15',
    releaseDate: '2020-06-15',
  },
}

const mobileOnlyCases = {
  'no date fields': {},
  'year range (start and end years)': { year: 2018, yearEnd: 2020 },
  'originalYear range': { originalYear: 2015, originalYearEnd: 2016 },
}

describe('Details component', () => {
  describe.each([
    ['Desktop view', false, dateCases],
    ['Mobile view', true, { ...dateCases, ...mobileOnlyCases }],
  ])('%s', (_, isXsmall, cases) => {
    beforeEach(() => {
      vi.mocked(useMediaQuery).mockReturnValue(isXsmall)
    })

    test.each(Object.entries(cases))(
      'renders correctly with %s',
      (_, dates) => {
        const record = {
          id: '123',
          name: 'Test Album',
          songCount: 12,
          duration: 3600,
          size: 102400,
          ...dates,
        }

        const { container } = render(
          <RecordContextProvider value={record}>
            <Details />
          </RecordContextProvider>,
        )

        expect(container).toMatchSnapshot()
      },
    )
  })
})

describe('AlbumDetails cover animation', () => {
  const albumRecord = {
    id: '123',
    name: 'Test Album',
    songCount: 12,
    duration: 3600,
    size: 102400,
  }
  const originalEnableCoverAnimation = config.enableCoverAnimation

  beforeEach(() => {
    vi.mocked(useMediaQuery).mockReturnValue(false)
  })

  afterEach(() => {
    config.enableCoverAnimation = originalEnableCoverAnimation
  })

  const renderAlbum = () =>
    render(
      <ThemeProvider theme={createTheme()}>
        <RecordContextProvider value={albumRecord}>
          <AlbumDetails />
        </RecordContextProvider>
      </ThemeProvider>,
    )

  test('applies noCoverAnimation when enableCoverAnimation is false', () => {
    config.enableCoverAnimation = false
    const { container } = renderAlbum()
    const cover = container.querySelector('[class*="coverParent"]')

    expect(cover).not.toBeNull()
    expect(cover.className).toMatch(/noCoverAnimation/)
  })

  test('omits noCoverAnimation when enableCoverAnimation is true', () => {
    config.enableCoverAnimation = true
    const { container } = renderAlbum()
    const cover = container.querySelector('[class*="coverParent"]')

    expect(cover).not.toBeNull()
    expect(cover.className).not.toMatch(/noCoverAnimation/)
  })
})

describe('AlbumDetails notes', () => {
  test.each([
    ['desktop', true],
    ['mobile', false],
  ])('shows the line breaks of the notes on %s', (_, matches) => {
    vi.mocked(useMediaQuery).mockReturnValue(matches)
    render(
      <ThemeProvider theme={createTheme()}>
        <RecordContextProvider
          value={{ id: '123', name: 'Test Album', notes: 'One.\n\nTwo.' }}
        >
          <AlbumDetails />
        </RecordContextProvider>
      </ThemeProvider>,
    )

    const notes = screen.getByText(/One\./).closest('[class*="-notes"]')
    expect(notes).toHaveStyle({ whiteSpace: 'pre-line' })
    expect(notes.textContent).toContain('One.\n\nTwo.')
  })
})
