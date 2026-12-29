import { baseUrl } from '../utils'
import {
  httpClient,
  clientUniqueId,
  clientUniqueIdHeader,
} from '../dataProvider'

const url = (command, id, options) => {
  const username = localStorage.getItem('username')
  const token = localStorage.getItem('subsonic-token')
  const salt = localStorage.getItem('subsonic-salt')
  if (!username || !token || !salt) {
    return ''
  }

  const params = new URLSearchParams()
  params.append('u', username)
  params.append('t', token)
  params.append('s', salt)
  params.append('f', 'json')
  params.append('v', '1.8.0')
  params.append('c', 'NavidromeUI')
  id && params.append('id', id)
  if (options) {
    if (options.ts) {
      options['_'] = new Date().getTime()
      delete options.ts
    }
    Object.keys(options).forEach((k) => {
      const value = options[k]
      // Handle array parameters by appending each value separately
      if (Array.isArray(value)) {
        value.forEach((v) => params.append(k, v))
      } else {
        params.append(k, value)
      }
    })
  }
  return `/rest/${command}?${params.toString()}`
}

// withCurrentCredentials renews the token of a stored Subsonic URL. Any other value stays the same.
const withCurrentCredentials = (value) => {
  if (typeof value !== 'string' || !value.startsWith(baseUrl('/rest/'))) {
    return value
  }
  const [path, query] = value.split('?')
  const params = new URLSearchParams(query)
  params.set('t', localStorage.getItem('subsonic-token'))
  params.set('s', localStorage.getItem('subsonic-salt'))
  return `${path}?${params}`
}

const ping = () => httpClient(url('ping'))

const reportPlaybackUrl = (mediaId, positionMs, state, mediaType = 'song') =>
  url('reportPlayback', null, { mediaId, mediaType, positionMs, state })

const reportPlayback = (mediaId, positionMs, state, mediaType) =>
  httpClient(reportPlaybackUrl(mediaId, positionMs, state, mediaType))

const reportPlaybackKeepalive = (mediaId, positionMs, state, mediaType) => {
  const u = reportPlaybackUrl(mediaId, positionMs, state, mediaType)
  if (u) {
    fetch(baseUrl(u), {
      keepalive: true,
      headers: { [clientUniqueIdHeader]: clientUniqueId },
    })
  }
}

const star = (id) => httpClient(url('star', id))

const unstar = (id) => httpClient(url('unstar', id))

const setRating = (id, rating) => httpClient(url('setRating', id, { rating }))

const download = (id, format = 'raw', bitrate = '0') =>
  (window.location.href = baseUrl(url('download', id, { format, bitrate })))

const startScan = (options) => httpClient(url('startScan', null, options))

const getScanStatus = () => httpClient(url('getScanStatus'))

const getNowPlaying = () => httpClient(url('getNowPlaying'))

const getAvatarUrl = (username, size) =>
  baseUrl(
    url('getAvatar', null, {
      username,
      ...(size && { size }),
    }),
  )

const getCoverArtUrl = (record, size, square) => {
  const suffix = record.imageHash ? '_' + record.imageHash : ''
  const options = {
    // A hash-suffixed url is already pixel-versioned; the buster would defeat immutable caching.
    ...(!record.imageHash && record.updatedAt && { _: record.updatedAt }),
    ...(size && { size }),
    ...(square && { square }),
  }

  // TODO Move this logic to server
  if (record.album) {
    return baseUrl(url('getCoverArt', 'mf-' + record.id + suffix, options))
  } else if (record.albumArtist) {
    return baseUrl(url('getCoverArt', 'al-' + record.id + suffix, options))
  } else if (record.sync !== undefined) {
    // This is a playlist
    return baseUrl(url('getCoverArt', 'pl-' + record.id + suffix, options))
  } else if (record.streamUrl !== undefined) {
    // This is a radio station
    return baseUrl(url('getCoverArt', 'ra-' + record.id + suffix, options))
  } else {
    return baseUrl(url('getCoverArt', 'ar-' + record.id + suffix, options))
  }
}

const getDiscCoverArtUrl = (albumId, discNumber, updatedAt, size) => {
  const options = {
    ...(updatedAt && { _: updatedAt }),
    ...(size && { size }),
  }
  return baseUrl(
    url('getCoverArt', 'dc-' + albumId + ':' + discNumber, options),
  )
}

const getArtistInfo = (id) => {
  return httpClient(url('getArtistInfo', id))
}

const getAlbumInfo = (id) => {
  return httpClient(url('getAlbumInfo', id))
}

const getSimilarSongs2 = (id, count = 100) => {
  return httpClient(url('getSimilarSongs2', id, { count }))
}

const getTopSongs = (artist, count = 50) => {
  return httpClient(url('getTopSongs', null, { artist, count }))
}

const getTranscodeDecision = async (songId, browserProfile) => {
  const { json } = await httpClient(
    url('getTranscodeDecision', null, { mediaId: songId, mediaType: 'song' }),
    { method: 'POST', body: JSON.stringify(browserProfile) },
  )
  const subsonicResponse = json['subsonic-response']
  if (subsonicResponse.status !== 'ok') {
    const err = subsonicResponse.error || {}
    throw new Error(`getTranscodeDecision error: ${err.code} ${err.message}`)
  }
  return subsonicResponse.transcodeDecision
}

const streamUrl = (id, options) => {
  return baseUrl(
    url('stream', id, {
      ts: true,
      ...options,
    }),
  )
}

export default {
  url,
  withCurrentCredentials,
  ping,
  reportPlayback,
  reportPlaybackKeepalive,
  download,
  star,
  unstar,
  setRating,
  startScan,
  getScanStatus,
  getNowPlaying,
  getCoverArtUrl,
  getDiscCoverArtUrl,
  getAvatarUrl,
  streamUrl,
  getAlbumInfo,
  getArtistInfo,
  getTopSongs,
  getSimilarSongs2,
  getTranscodeDecision,
}
