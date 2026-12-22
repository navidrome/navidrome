import { useState } from 'react'
import { useDispatch } from 'react-redux'
import { useTranslate } from 'react-admin'
import { Link } from 'react-router-dom'
import { Button, TextField } from '@material-ui/core'
import { FiSearch, FiPlay, FiChevronRight } from 'react-icons/fi'
import { Artwork } from '../common/Artwork'
import { setTrack } from '../actions'
import { formatDuration } from '../utils'

export const SearchBox = ({ initial = '', onSearch, radio = false }) => {
  const [text, setText] = useState(initial)
  const t = useTranslate()
  return (
    <form
      className="crate-form"
      onSubmit={(e) => {
        e.preventDefault()
        if (text.trim().length >= 2) onSearch(text.trim())
      }}
    >
      <TextField
        fullWidth
        variant="outlined"
        label={t(radio ? 'crate.localHint' : 'crate.hint')}
        value={text}
        inputProps={{ maxLength: 150 }}
        onChange={(e) => setText(e.target.value)}
      />
      <Button
        type="submit"
        color="primary"
        variant="contained"
        disabled={text.trim().length < 2}
        startIcon={<FiSearch />}
      >
        {t('ra.action.search')}
      </Button>
    </form>
  )
}

export const Rail = ({ title, items, type = 'album', more }) => {
  const t = useTranslate()
  if (!items?.length) return null
  return (
    <section>
      <div className="crate-heading">
        <h2>{title}</h2>
        {more && (
          <Button component={Link} to={more} endIcon={<FiChevronRight />}>
            {t('crate.seeAll')}
          </Button>
        )}
      </div>
      <div className={'crate-rail crate-' + type}>
        {items.map((record) => (
          <Link key={record.id} to={`/${type}/${record.id}/show`}>
            <Artwork className="crate-cover" record={record} />
            <strong>{record.name}</strong>
            {type === 'album' && (
              <small>
                {[record.albumArtist, record.maxYear]
                  .filter(Boolean)
                  .join(' · ')}
              </small>
            )}
          </Link>
        ))}
      </div>
    </section>
  )
}

export const LocalRow = ({
  record,
  type = 'song',
  featured = false,
  onRadio,
  disabled,
}) => {
  const t = useTranslate()
  const dispatch = useDispatch()
  const song = type === 'song'
  const label = record.title || record.name
  return (
    <div className={'crate-row' + (featured ? ' crate-hit' : '')}>
      <Artwork className="crate-cover" record={record} />
      <div>
        <strong>{label}</strong>
        <small>
          {song
            ? [record.artist, record.album, formatDuration(record.duration)]
                .filter(Boolean)
                .join(' · ')
            : [
                t('resources.' + type + '.name', { smart_count: 1 }),
                record.albumArtist,
              ]
                .filter(Boolean)
                .join(' · ')}
        </small>
      </div>
      {song ? (
        <Button
          color="primary"
          disabled={disabled}
          aria-label={
            (onRadio ? t('crate.mix') : t('crate.play')) + ' ' + label
          }
          startIcon={<FiPlay />}
          onClick={() =>
            onRadio ? onRadio(record) : dispatch(setTrack(record))
          }
        >
          {onRadio ? t('crate.mix') : t('crate.play')}
        </Button>
      ) : (
        <Button
          color="primary"
          component={Link}
          to={`/${type}/${record.id}/show`}
          endIcon={<FiChevronRight />}
        >
          {t('crate.open')}
        </Button>
      )}
    </div>
  )
}
