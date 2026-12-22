import { useEffect, useRef, useState } from 'react'
import { useTranslate } from 'react-admin'
import { useDispatch } from 'react-redux'
import {
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  LinearProgress,
} from '@material-ui/core'
import { FiMusic } from 'react-icons/fi'
import { useDirectDataProvider } from '../dataProvider'
import { formatBytes, formatDuration } from '../utils'
import { setTrack } from '../actions'
import { LocalRow, Rail } from './Library'
import { list, owned, queueSongs, topMatch } from './discovery'

const Results = ({ query, admin, connected, radio, onQueued }) => {
  const provider = useDirectDataProvider()
  const call = provider.discover
  const dispatch = useDispatch()
  const translate = useTranslate()
  const t = (key) => translate('crate.' + key)
  const [local, setLocal] = useState(null)
  const [catalogue, setCatalogue] = useState(null)
  const [expanded, setExpanded] = useState(false)
  const [peer, setPeer] = useState(null)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')
  const [mix, setMix] = useState([])
  const [offer, setOffer] = useState(null)
  const [accepted, setAccepted] = useState(false)
  const peers = useRef(null)
  const online = admin && !radio

  useEffect(() => {
    let active = true
    Promise.all([
      list(provider, 'song', 'title', { title: query }, 50, 'ASC'),
      radio ? [] : list(provider, 'album', 'name', { name: query }, 12, 'ASC'),
      radio ? [] : list(provider, 'artist', 'name', { name: query }, 12, 'ASC'),
    ])
      .then(([songs, albums, artists]) => {
        if (active) setLocal({ songs, albums, artists })
      })
      .catch(() => {
        if (active) setLocal(false)
      })
    if (online)
      call('catalogue', { query })
        .then((rows) => {
          if (active) setCatalogue(rows)
        })
        .catch(() => {
          if (active) setCatalogue(false)
        })
    return () => {
      active = false
    }
  }, [provider, call, online, radio, query])

  const run = async (fn) => {
    setBusy(true)
    setMessage('')
    try {
      await fn()
    } catch (error) {
      setMessage(
        error.status === 409
          ? 'alreadyQueued'
          : error.status === 507
            ? 'lowSpace'
            : 'error',
      )
    } finally {
      setBusy(false)
    }
  }
  const find = (text, id) =>
    run(async () => {
      setPeer({ text, rows: [] })
      peers.current.scrollIntoView({ block: 'start' })
      if (!id) {
        const search = await call('search', { query: text })
        id = search.id
        await new Promise((resolve) => setTimeout(resolve, 4000))
      }
      const rows = await call('results', { id })
      setPeer({ text, id, rows })
      if (!rows.length) setMessage('none')
    })

  const startRadio = (seed) =>
    run(async () => {
      setMix([])
      const ids = await call('radio', { id: seed.id }).catch(() => [])
      let related
      if (ids.length) {
        const { data } = await provider.getMany('song', { ids })
        related = ids.map((id) => data.find((song) => song.id === id))
      } else {
        const data = await list(
          provider,
          'song',
          'title',
          { title: seed.artist.split(';')[0] },
          50,
          'ASC',
        )
        related = data.filter(
          (song) =>
            song.artistId === seed.artistId ||
            song.albumArtistId === seed.albumArtistId,
        )
        setMessage('fallback')
      }
      const songs = [
        seed,
        ...related
          .filter((song) => song && !song.missing && song.id !== seed.id)
          .slice(0, 25),
      ]
      if (songs.length === 1) return setMessage('noMix')
      setMix(songs)
      dispatch(queueSongs(songs))
    })

  const { songs = [], albums = [], artists = [] } = local || {}
  const hit = !radio && topMatch(query, songs, albums, artists)
  const rest = (items) => items.filter((record) => record !== hit?.record)
  const remaining = rest(songs)
  const waiting = local === null || (online && catalogue === null)
  return (
    <>
      <section ref={peers} className="crate-peer">
        {online && connected && (
          <div className="crate-heading">
            <div>
              <strong>{query}</strong>
              <small>{t('peerIntro')}</small>
            </div>
            <Button
              color="primary"
              disabled={busy || !connected}
              onClick={() => find(query)}
            >
              {t('find')}
            </Button>
          </div>
        )}
        {busy && <LinearProgress aria-label={t('busy')} />}
        {message && <p role="status">{t(message)}</p>}
        {peer?.id && (
          <>
            <div className="crate-heading">
              <h2>
                {t('peers')} · {peer.text}
              </h2>
              <Button disabled={busy} onClick={() => find(peer.text, peer.id)}>
                {t('refresh')}
              </Button>
            </div>
            {peer.rows.map((row) => (
              <div className="crate-row" key={row.id}>
                <div>
                  <strong>{row.title}</strong>
                  <small>
                    {[
                      row.format,
                      row.bitRate && row.bitRate + ' kbps',
                      row.duration && formatDuration(row.duration),
                      formatBytes(row.size, 1),
                      row.peer,
                      row.queue > 0 &&
                        translate('crate.queue', { count: row.queue }),
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  </small>
                </div>
                <Button
                  color="primary"
                  disabled={busy || !connected}
                  onClick={() => {
                    setAccepted(false)
                    setOffer(row)
                  }}
                >
                  {t('download')}
                </Button>
              </div>
            ))}
          </>
        )}
      </section>
      {waiting && <LinearProgress aria-label={t('busy')} />}
      {local === false && <p role="alert">{t('error')}</p>}
      {local && !hit && !songs.length && <p>{t('noLocal')}</p>}
      {hit && (
        <section>
          <h2>{t('top')}</h2>
          <LocalRow {...hit} featured />
        </section>
      )}
      {!!mix.length && (
        <section>
          <h2>{t('recommendations')}</h2>
          <ol>
            {mix.map((song) => (
              <li key={song.id}>
                {song.artist} — {song.title}
              </li>
            ))}
          </ol>
        </section>
      )}
      <Rail
        items={rest(artists)}
        title={translate('resources.artist.name', { smart_count: 2 })}
        type="artist"
      />
      <Rail
        items={rest(albums)}
        title={translate('resources.album.name', { smart_count: 2 })}
      />
      {!!remaining.length && (
        <section>
          <div className="crate-heading">
            <h2>{t('library')}</h2>
            {remaining.length > 5 && (
              <Button onClick={() => setExpanded(!expanded)}>
                {t(expanded ? 'less' : 'more')}
              </Button>
            )}
          </div>
          {remaining.slice(0, expanded ? remaining.length : 5).map((song) => (
            <LocalRow
              key={song.id}
              record={song}
              disabled={radio && busy}
              onRadio={radio ? startRadio : null}
            />
          ))}
        </section>
      )}
      {online && catalogue === false && (
        <p role="alert">{t('catalogueError')}</p>
      )}
      {online && catalogue?.length === 0 && <p>{t('noOnline')}</p>}
      {online && catalogue?.length > 0 && (
        <section>
          <h2>
            {t(catalogue[0].source === 'itunes' ? 'itunes' : 'catalogue')}
          </h2>
          {catalogue.map((row) => {
            const song = owned(row, songs)
            const art =
              row.art ||
              (row.release &&
                'https://coverartarchive.org/release/' +
                  row.release +
                  '/front-250')
            return (
              <div key={row.id} className="crate-row">
                <span className="crate-thumb">
                  <FiMusic />
                  {art && (
                    <img
                      alt=""
                      referrerPolicy="no-referrer"
                      loading="lazy"
                      src={art}
                      onError={(e) => {
                        e.currentTarget.hidden = true
                      }}
                    />
                  )}
                </span>
                <div>
                  <strong>{row.title}</strong>
                  <small>
                    {[row.artist, row.album, row.year, song && t('library')]
                      .filter(Boolean)
                      .join(' · ')}
                  </small>
                </div>
                {song ? (
                  <Button
                    color="primary"
                    onClick={() => dispatch(setTrack(song))}
                  >
                    {t('play')}
                  </Button>
                ) : (
                  <Button
                    color="primary"
                    disabled={busy || !connected}
                    onClick={() =>
                      find((row.artist + ' ' + row.title).trim().slice(0, 150))
                    }
                  >
                    {t('find')}
                  </Button>
                )}
              </div>
            )
          })}
        </section>
      )}
      <Dialog open={!!offer} onClose={() => setOffer(null)}>
        <DialogTitle>{offer?.title}</DialogTitle>
        <DialogContent>
          <FormControlLabel
            control={
              <Checkbox
                checked={accepted}
                onChange={(e) => setAccepted(e.target.checked)}
              />
            }
            label={t('accept')}
          />
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setOffer(null)}>
            {translate('ra.action.cancel')}
          </Button>
          <Button
            disabled={!accepted || busy}
            color="primary"
            onClick={() =>
              run(async () => {
                setOffer(null)
                await call('download', { id: offer.id, authorized: accepted })
                onQueued()
              })
            }
          >
            {t('download')}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  )
}
export default Results
