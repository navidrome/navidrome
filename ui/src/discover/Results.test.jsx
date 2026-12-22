import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Results from './Results'

const { provider, dispatch } = vi.hoisted(() => ({
  provider: { getList: vi.fn(), discover: vi.fn() },
  dispatch: vi.fn(),
}))
vi.mock('react-admin', () => ({ useTranslate: () => (key) => key }))
vi.mock('react-redux', () => ({ useDispatch: () => dispatch }))
vi.mock('../dataProvider', () => ({ useDirectDataProvider: () => provider }))
vi.mock('../common/Artwork', () => ({ Artwork: () => null }))

const song = { id: 'track', title: 'Serenity', artist: 'HYBS', duration: 223 }
const show = (admin) =>
  render(
    <MemoryRouter>
      <Results query="Serenity" admin={admin} connected />
    </MemoryRouter>,
  )

describe('Discover results', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    provider.getList.mockImplementation(async (resource) => ({
      data: resource === 'song' ? [song] : [],
    }))
  })
  it('keeps local playback available during a catalogue outage without broadcasting the query', async () => {
    provider.discover.mockRejectedValue(new Error('offline'))
    show(true)
    expect(await screen.findByText('crate.catalogueError')).toBeTruthy()
    fireEvent.click(await screen.findByLabelText('crate.play Serenity'))
    expect(dispatch).toHaveBeenCalledWith(
      expect.objectContaining({ data: song }),
    )
    expect(provider.discover.mock.calls).toEqual([
      ['catalogue', { query: 'Serenity' }],
    ])
  })
  it('keeps non-admin searches entirely local', async () => {
    show(false)
    expect(await screen.findByLabelText('crate.play Serenity')).toBeTruthy()
    expect(provider.discover).not.toHaveBeenCalled()
    expect(screen.queryByText('crate.find')).toBeNull()
  })
  it('offers playback for matching catalogue recordings and peer lookup for other recordings', async () => {
    provider.discover.mockResolvedValue([
      { id: 1, title: 'Serenity', artist: 'HYBS' },
      { id: 2, title: 'Another track', artist: 'HYBS' },
    ])
    show(true)
    const remote = await screen.findByText('Another track')
    expect(remote.closest('.crate-row').textContent).toContain('crate.find')
    expect(await screen.findByText(/HYBS · crate.library/)).toBeTruthy()
    expect(screen.getAllByText('crate.play')).toHaveLength(2)
  })
})
