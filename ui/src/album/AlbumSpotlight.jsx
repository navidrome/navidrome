import { useState } from 'react'
import { useDispatch } from 'react-redux'
import { Link } from 'react-router-dom'
import {
  linkToRecord,
  ReferenceManyField,
  useListContext,
  useTranslate,
} from 'react-admin'
import { IconButton } from '@material-ui/core'
import { FiChevronLeft, FiChevronRight, FiDisc } from 'react-icons/fi'
import Skeleton from '@material-ui/lab/Skeleton'
import PlayArrowIcon from '@material-ui/icons/PlayArrow'
import {
  AlbumContextMenu,
  ArtistLinkField,
  DurationField,
  PlayButton,
  QualityInfo,
  SongContextMenu,
} from '../common'
import { AlbumDatesField } from './AlbumDatesField'
import { Artwork } from '../common/Artwork'
import { playTracks } from '../actions'
import { useAlbumDrag } from './useAlbumDrag'
import './AlbumSpotlight.css'

const Tracks = () => {
  const { data, ids, loaded } = useListContext()
  const dispatch = useDispatch()
  const translate = useTranslate()
  if (!loaded)
    return <Skeleton variant="rect" height={68} className="spotlight-track" />
  return ids?.map((id, index) => {
    const track = data[id]
    if (!track) return null
    return (
      <div className="spotlight-track" key={id}>
        <button
          className="track-play"
          disabled={track.missing}
          onClick={() => dispatch(playTracks(data, ids, id))}
          aria-label={
            translate('resources.album.actions.playAll') + ' ' + track.title
          }
        >
          <span className="track-index">{index + 1}</span>
          <PlayArrowIcon />
          <Artwork record={track} square className="track-cover" title="" />
          <span className="track-info">
            <strong>{track.title}</strong>
            <span>{track.artist}</span>
          </span>
        </button>
        <QualityInfo record={track} />
        <DurationField record={track} source="duration" />
        <SongContextMenu className="track-actions" record={track} />
      </div>
    )
  })
}

export const AlbumSpotlight = ({ albums, basePath, single }) => {
  const [selected, setSelected] = useState()
  const translate = useTranslate()
  const index = Math.max(
    0,
    albums.findIndex((album) => album.id === selected),
  )
  const record = albums[index]
  const dragAlbumRef = useAlbumDrag(record.id)
  const move = (delta) =>
    setSelected(albums[(index + delta + albums.length) % albums.length].id)
  const url = linkToRecord(basePath, record.id, 'show')
  const count = record.songCount
  return (
    <>
      <section
        className={single ? 'album-spotlight' : 'album-spotlight collection'}
      >
        <div className="spotlight-backdrop" aria-hidden="true">
          <Artwork record={record} square title="" />
        </div>
        <div className="spotlight-copy" aria-live="polite">
          <div className="spotlight-label">
            <FiDisc size={18} />
            {translate('resources.album.spotlight')}
          </div>
          <h1 key={record.id}>
            <Link to={url} title={record.name}>
              {record.name}
            </Link>
          </h1>
          <div className="spotlight-meta">
            <div>
              <ArtistLinkField record={record} />
            </div>
            <AlbumDatesField record={record} />
            <span>
              {count} {translate('resources.song.name', { smart_count: count })}
            </span>
            <DurationField record={record} source="duration" />
          </div>
          <div className="spotlight-actions">
            <PlayButton
              record={record}
              label={translate('resources.album.actions.playAll')}
            />
            <AlbumContextMenu record={record} color="white" />
          </div>
        </div>
        <Link
          className="spotlight-sleeve"
          to={url}
          ref={dragAlbumRef}
          aria-label={record.name}
        >
          <div className="spotlight-vinyl" />
          <Artwork
            record={record}
            square
            key={record.id}
            className="spotlight-cover"
            title={record.name}
          />
        </Link>
        {albums.length > 1 && (
          <div className="spotlight-controls">
            <IconButton
              aria-label={translate('ra.navigation.prev')}
              onClick={() => move(-1)}
            >
              <FiChevronLeft />
            </IconButton>
            <IconButton
              aria-label={translate('ra.navigation.next')}
              onClick={() => move(1)}
            >
              <FiChevronRight />
            </IconButton>
          </div>
        )}
      </section>
      <div className="spotlight-heading">
        <h2>
          {translate(single ? 'resources.song.name' : 'resources.album.name', {
            smart_count: 2,
          })}
        </h2>
      </div>
      {single && (
        <ReferenceManyField
          basePath={basePath}
          record={record}
          resource="album"
          reference="song"
          target="album_id"
          sort={{ field: 'album', order: 'ASC' }}
          perPage={0}
        >
          <Tracks />
        </ReferenceManyField>
      )}
    </>
  )
}
