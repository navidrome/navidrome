import { playTracks } from '../actions'

export const list = async (
  provider,
  resource,
  field,
  filter = {},
  perPage = 12,
  order = 'DESC',
) => {
  const { data } = await provider.getList(resource, {
    pagination: { page: 1, perPage },
    sort: { field, order },
    filter: { missing: false, ...filter },
  })
  return data
}

export const queueSongs = (songs) =>
  playTracks(
    Object.fromEntries(songs.map((song) => [song.id, song])),
    songs.map((song) => song.id),
  )

export const dailyMix = (sources, day = Math.floor(Date.now() / 86400000)) => {
  const tracks = new Map()
  const length = Math.max(...sources.map((group) => group.length))
  for (let i = 0; i < length; i++) {
    for (const group of sources) {
      if (i >= group.length) continue
      const song = group[(i + day) % group.length]
      if (!song.missing) tracks.set(song.id, song)
      if (tracks.size === 25) return Array.from(tracks.values())
    }
  }
  return Array.from(tracks.values())
}

const normalize = (value) => value.toLowerCase().replace(/[^\p{L}\p{N}]/gu, '')
export const owned = (recording, songs) =>
  songs.find(
    (song) =>
      normalize(song.title) === normalize(recording.title) &&
      song.artist
        .split(';')
        .some((artist) => normalize(artist) === normalize(recording.artist)),
  )

export const topMatch = (query, songs, albums, artists) => {
  const exact = (name) => name.trim().toLowerCase() === query.toLowerCase()
  for (const [type, items] of [
    ['song', songs],
    ['artist', artists],
    ['album', albums],
  ]) {
    const record = items.find((item) => exact(item.title || item.name))
    if (record) return { type, record }
  }
  if (songs.length) return { type: 'song', record: songs[0] }
  if (artists.length) return { type: 'artist', record: artists[0] }
  if (albums.length) return { type: 'album', record: albums[0] }
}
