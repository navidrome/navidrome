import { dailyMix, owned, topMatch } from './discovery'

describe('daily mix', () => {
  it('rotates the sources daily, omitting missing songs and repeated IDs', () => {
    const recent = [{ id: 'a' }, { id: 'b' }]
    const added = [{ id: 'a' }, { id: 'c' }, { id: 'd', missing: true }]
    expect(dailyMix([recent, [], added], 0).map((song) => song.id)).toEqual([
      'a',
      'b',
      'c',
    ])
    expect(dailyMix([recent, [], added], 1).map((song) => song.id)).toEqual([
      'b',
      'c',
      'a',
    ])
  })
  it('includes new music when there is no listening history', () => {
    const tracks = Array.from({ length: 30 }, (_, id) => ({ id }))
    const mix = dailyMix([[], [], tracks], 27)
    expect(mix).toHaveLength(25)
    expect(mix.slice(0, 4).map((song) => song.id)).toEqual([27, 28, 29, 0])
  })
})

describe('search', () => {
  const song = { title: 'Good Care', artist: 'HYBS; Slchld' }
  it('prioritises an exact local artist over a partial song result', () => {
    const artist = { name: 'HYBS' }
    expect(topMatch('hybs', [song], [], [artist])).toEqual({
      type: 'artist',
      record: artist,
    })
  })
  it('recognises credits and punctuation while distinguishing different artists', () => {
    expect(owned({ title: 'Good Care!', artist: 'slchld' }, [song])).toBe(song)
    expect(
      owned({ title: 'Good Care', artist: 'Another Band' }, [song]),
    ).toBeUndefined()
  })
})
