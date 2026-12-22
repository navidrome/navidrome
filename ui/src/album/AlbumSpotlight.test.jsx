import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'
import { AlbumSpotlight } from './AlbumSpotlight'

vi.mock('react-admin', () => ({
  linkToRecord: (base, id) => base + '/' + id + '/show',
  useTranslate: () => (key) => key,
  ReferenceManyField: ({ children }) => children,
  useListContext: () => ({
    loaded: true,
    data: { t1: { id: 't1', title: 'Stay' } },
    ids: ['t1'],
  }),
}))
vi.mock('react-redux', () => ({ useDispatch: () => vi.fn() }))
vi.mock('./useAlbumDrag', () => ({ useAlbumDrag: () => null }))
vi.mock('./AlbumDatesField', () => ({ AlbumDatesField: () => null }))
vi.mock('../common/Artwork', () => ({ Artwork: () => null }))
vi.mock('../common', () => ({
  AlbumContextMenu: () => null,
  ArtistLinkField: () => null,
  DurationField: () => null,
  PlayButton: ({ record }) => <button>Play {record.name}</button>,
  QualityInfo: () => null,
  SongContextMenu: () => null,
}))

const albums = [
  { id: 'a', name: 'First' },
  { id: 'b', name: 'Second' },
]

describe('AlbumSpotlight', () => {
  it('wraps around in both directions and updates the link and play target together', () => {
    render(
      <MemoryRouter>
        <AlbumSpotlight albums={albums} basePath="/album" />
      </MemoryRouter>,
    )
    fireEvent.click(screen.getByLabelText('ra.navigation.prev'))
    expect(
      screen
        .getByRole('heading', { level: 1 })
        .querySelector('a')
        .getAttribute('href'),
    ).toBe('/album/b/show')
    expect(screen.getByText('Play Second')).toBeTruthy()
    fireEvent.click(screen.getByLabelText('ra.navigation.next'))
    expect(screen.getByText('Play First')).toBeTruthy()
    expect(screen.queryByText('Stay')).toBeNull()
  })

  it('shows the track list for a single album with no navigation arrows', () => {
    render(
      <MemoryRouter>
        <AlbumSpotlight albums={albums.slice(0, 1)} basePath="/album" single />
      </MemoryRouter>,
    )
    expect(screen.getByText('Stay')).toBeTruthy()
    expect(screen.queryByLabelText('ra.navigation.next')).toBeNull()
  })
})
