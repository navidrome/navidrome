import { describe, test, expect, vi } from 'vitest'
import { render } from '@testing-library/react'
import { RecordContextProvider } from 'react-admin'
import { AlbumDatesField } from './AlbumDatesField'
import { formatRange } from '../common/index.js'

vi.mock('../common/index.js', () => ({
  formatRange: vi.fn(),
}))

describe('AlbumDatesField', () => {
  test.each([
    ['nothing when yearRange is "0"', '0', '2020-01-01', ''],
    ['nothing when releaseYear is "0"', '2020', '0-01-01', ''],
    ['only yearRange when releaseYear is undefined', '2020', undefined, '2020'],
    [
      'both years when they are different',
      '2018',
      '2020-01-01',
      '♫ 2018 · ○ 2020',
    ],
    [
      'only yearRange when both years are the same',
      '2020',
      '2020-01-01',
      '2020',
    ],
  ])('renders %s', (_, yearRange, releaseDate, expected) => {
    vi.mocked(formatRange).mockReturnValue(yearRange)

    const { container } = render(
      <RecordContextProvider value={{ releaseDate }}>
        <AlbumDatesField />
      </RecordContextProvider>,
    )

    expect(container.textContent).toBe(expected)
  })
})
