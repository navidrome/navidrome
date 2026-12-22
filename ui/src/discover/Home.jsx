import { useState, useEffect } from 'react'
import { useDispatch, useSelector } from 'react-redux'
import { useHistory } from 'react-router-dom'
import { Title, usePermissions, useTranslate } from 'react-admin'
import { Button, LinearProgress } from '@material-ui/core'
import { FiPlay } from 'react-icons/fi'
import { Title as PageTitle } from '../common'
import { Artwork } from '../common/Artwork'
import { useDirectDataProvider } from '../dataProvider'
import config from '../config'
import { dailyMix, list, queueSongs } from './discovery'
import { SearchBox, LocalRow, Rail } from './Library'
import NewReleases from './NewReleases'
import './discover.css'

const loadHome = async (provider) => {
  const [
    recent,
    top,
    favourites,
    added,
    albums,
    played,
    liked,
    latest,
    artists,
  ] = await Promise.all([
    list(provider, 'song', 'play_date', {}, 12),
    list(provider, 'song', 'play_count', {}, 25),
    config.enableFavourites
      ? list(provider, 'song', 'starred_at', { starred: true }, 25)
      : [],
    list(provider, 'song', 'recently_added', {}, 40),
    list(provider, 'album', 'recently_added'),
    list(provider, 'album', 'play_date', { recently_played: true }),
    config.enableFavourites
      ? list(provider, 'album', 'starred_at', { starred: true })
      : [],
    list(provider, 'album', 'max_year'),
    list(provider, 'artist', 'play_count', {}, 40),
  ])
  const history = recent.filter((song) => song.playDate || song.playCount)
  const mix = dailyMix([
    history,
    favourites,
    top.filter((song) => song.playCount),
    added,
  ])
  const featured = new Set(
    mix.flatMap((song) => [song.artistId, song.albumArtistId]),
  )
  return {
    mix,
    history,
    albums,
    played,
    liked,
    latest: latest.filter((a) => a.maxYear > 0),
    artists: artists
      .sort((a, b) => Number(featured.has(b.id)) - Number(featured.has(a.id)))
      .slice(0, 12),
  }
}

const Home = () => {
  const t = useTranslate()
  const { permissions } = usePermissions()
  const provider = useDirectDataProvider()
  const dispatch = useDispatch()
  const history = useHistory()
  const libraries = useSelector((state) => state.library?.selectedLibraries)
  const version = useSelector((state) => state.admin.ui.viewVersion)
  const [data, setData] = useState(null)
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    let active = true
    setData(null)
    loadHome(provider)
      .then((result) => {
        if (active) setData(result)
      })
      .catch(() => {
        if (active) setData(false)
      })
    return () => {
      active = false
    }
  }, [libraries, provider, retry, version])
  const mix = data?.mix || []
  const covers = Array.from(
    new Map(mix.map((song) => [song.albumId, song])).values(),
  ).slice(0, 3)
  const artists = [
    ...new Set(mix.map((song) => song.artist.split(';')[0])),
  ].slice(0, 4)
  return (
    <main className="crate-discover crate-home">
      <Title title={<PageTitle subTitle={t('crate.home')} />} />
      <SearchBox
        onSearch={(query) =>
          history.push('/discover?q=' + encodeURIComponent(query))
        }
      />
      {data === null && <LinearProgress />}
      {data === false && (
        <p role="alert">
          {t('crate.error')}{' '}
          <Button onClick={() => setRetry(retry + 1)}>
            {t('crate.tryAgain')}
          </Button>
        </p>
      )}
      {data && !mix.length && <p>{t('crate.noMusic')}</p>}
      {mix.length > 0 && (
        <>
          <section className="crate-mix">
            <div>
              <h1>{t('crate.made')}</h1>
              <p>
                {t('crate.daily', {
                  smart_count: mix.length,
                  artists: artists.join(', '),
                })}
              </p>
              <Button
                variant="contained"
                color="primary"
                startIcon={<FiPlay fill="currentColor" />}
                onClick={() => dispatch(queueSongs(mix))}
              >
                {t('crate.playMix')}
              </Button>
            </div>
            <div className="crate-deck" aria-hidden="true">
              {covers.map((song) => (
                <Artwork key={song.id} className="crate-cover" record={song} />
              ))}
            </div>
          </section>
          {!!data.history.length && (
            <section>
              <h2>{t('crate.continue')}</h2>
              {data.history.slice(0, 3).map((song) => (
                <LocalRow key={song.id} record={song} />
              ))}
            </section>
          )}
          <Rail
            title={t('resources.album.lists.recentlyAdded')}
            items={data.albums}
            more="/album/recentlyAdded"
          />
          <Rail
            title={t('crate.recommended')}
            type="artist"
            items={data.artists}
            more="/artist"
          />
          {permissions === 'admin' && data.artists.length > 0 && (
            <NewReleases artists={data.artists} />
          )}
          <Rail
            title={t('resources.album.lists.recentlyPlayed')}
            items={data.played}
            more="/album/recentlyPlayed"
          />
          <Rail
            title={t('resources.album.lists.starred')}
            items={data.liked}
            more="/album/starred"
          />
          <Rail title={t('crate.latest')} items={data.latest} />
        </>
      )}
    </main>
  )
}
export default Home
