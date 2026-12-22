import React, { useState } from 'react'
import PropTypes from 'prop-types'
import PlayArrowIcon from '@material-ui/icons/PlayArrow'
import { Button, IconButton, CircularProgress } from '@material-ui/core'
import { useDispatch } from 'react-redux'
import { useDataProvider, useNotify } from 'react-admin'
import { playTracks } from '../actions'

export const PlayButton = ({ record, size, className, label }) => {
  let extractSongsData = function (response) {
    const data = response.data.reduce(
      (acc, cur) => ({ ...acc, [cur.id]: cur }),
      {},
    )
    const ids = response.data.map((r) => r.id)
    return { data, ids }
  }
  const dataProvider = useDataProvider()
  const dispatch = useDispatch()
  const notify = useNotify()
  const [loading, setLoading] = useState(false)
  const playAlbum = (record) => {
    setLoading(true)
    dataProvider
      .getList('song', {
        pagination: { page: 1, perPage: -1 },
        sort: { field: 'album', order: 'ASC' },
        filter: {
          album_id: record.id,
          disc_number: record.discNumber,
        },
      })
      .then((response) => {
        let { data, ids } = extractSongsData(response)
        dispatch(playTracks(data, ids))
      })
      .catch(() => notify('ra.page.error', 'warning'))
      .finally(() => setLoading(false))
  }

  const Control = label ? Button : IconButton
  return (
    <Control
      onClick={(e) => {
        e.stopPropagation()
        e.preventDefault()
        playAlbum(record)
      }}
      aria-label={label || 'play'}
      disabled={loading}
      aria-busy={loading}
      className={className}
      size={size}
    >
      {loading ? (
        <CircularProgress size={20} color="inherit" />
      ) : (
        <PlayArrowIcon fontSize={size} />
      )}
      {label}
    </Control>
  )
}

PlayButton.propTypes = {
  record: PropTypes.object.isRequired,
  size: PropTypes.string,
  label: PropTypes.string,
  className: PropTypes.string,
}

PlayButton.defaultProps = {
  size: 'small',
}
