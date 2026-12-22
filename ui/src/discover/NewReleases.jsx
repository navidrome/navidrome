import { useState } from 'react'
import { useTranslate } from 'react-admin'
import { Link } from 'react-router-dom'
import { Button, LinearProgress } from '@material-ui/core'
import { FiSearch } from 'react-icons/fi'
import { useDirectDataProvider } from '../dataProvider'

const NewReleases = ({ artists }) => {
  const t = useTranslate()
  const { discover } = useDirectDataProvider()
  const [selected, setSelected] = useState('')
  const [records, setRecords] = useState([])
  const check = async (artist) => {
    setSelected(artist)
    setRecords(null)
    const rows = await discover('catalogue', {
      query: artist,
      recent: true,
    }).catch(() => false)
    setRecords(rows)
  }
  return (
    <section>
      <h2>{t('crate.newReleases')}</h2>
      <p>{t('crate.releaseInfo')}</p>
      <div className="crate-choices">
        {artists
          .filter((a) => a.name.length >= 2)
          .slice(0, 6)
          .map(({ id, name }) => (
            <Button
              key={id}
              color="primary"
              disabled={records === null}
              aria-pressed={selected === name}
              variant={selected === name ? 'contained' : 'outlined'}
              onClick={() => check(name)}
            >
              {name}
            </Button>
          ))}
      </div>
      {records === null && <LinearProgress aria-label={t('crate.busy')} />}
      {records === false && <p role="alert">{t('crate.catalogueError')}</p>}
      {selected && records?.length === 0 && (
        <p role="status">{t('crate.noReleases', { artist: selected })}</p>
      )}
      {records?.length > 0 && (
        <>
          <p>
            {t(
              records[0].source === 'itunes'
                ? 'crate.itunes'
                : 'crate.catalogue',
            )}
          </p>
          {records.slice(0, 5).map((record) => (
            <div className="crate-row" key={record.id}>
              <div>
                <strong>{record.title}</strong>
                <small>
                  {[record.artist, record.album, record.date]
                    .filter(Boolean)
                    .join(' · ')}
                </small>
              </div>
              <Button
                component={Link}
                color="primary"
                startIcon={<FiSearch />}
                to={
                  '/discover?q=' +
                  encodeURIComponent(selected + ' ' + record.title)
                }
              >
                {t('ra.action.search')}
              </Button>
            </div>
          ))}
        </>
      )}
    </section>
  )
}
export default NewReleases
