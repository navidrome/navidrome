import { useEffect, useState } from 'react'
import { Title, usePermissions, useTranslate } from 'react-admin'
import { useSelector } from 'react-redux'
import { useHistory, useLocation } from 'react-router-dom'
import { Button, Tab, Tabs } from '@material-ui/core'
import { FiDownload, FiRadio, FiSearch } from 'react-icons/fi'
import { useDirectDataProvider } from '../dataProvider'
import { Title as PageTitle } from '../common'
import { SearchBox } from './Library'
import Activity from './Activity'
import Results from './Results'
import './discover.css'

const modes = { search: FiSearch, radio: FiRadio, downloads: FiDownload }

const Discover = () => {
  const { permissions } = usePermissions()
  const admin = permissions === 'admin'
  const { discover: call } = useDirectDataProvider()
  const location = useLocation()
  const history = useHistory()
  const translate = useTranslate()
  const t = (key) => translate('crate.' + key)
  const libraries = useSelector((state) => state.library?.selectedLibraries)
  const [mode, setMode] = useState('search')
  const [search, setSearch] = useState({
    query: new URLSearchParams(location.search).get('q')?.trim().slice(0, 150),
    searchVersion: 0,
    radioVersion: 0,
  })
  const [status, setStatus] = useState(null)
  const [rows, setRows] = useState(null)
  const [retry, setRetry] = useState(0)
  const [queued, setQueued] = useState(false)
  const downloads = mode === 'downloads'
  const radio = mode === 'radio'
  useEffect(() => {
    if (!admin || radio) return
    let active = true
    let timer
    const load = async () => {
      const info = await call('status').catch(() => false)
      if (!active) return
      setStatus(info)
      if (downloads) {
        const transfers = await call('transfers').catch(() => false)
        if (active) setRows(transfers)
      }
      if (active) timer = setTimeout(load, 5000)
    }
    load()
    return () => {
      active = false
      clearTimeout(timer)
    }
  }, [admin, downloads, radio, retry, call])

  if (!permissions) return null
  return (
    <main className="crate-discover">
      <Title title={<PageTitle subTitle={t('discover')} />} />
      {admin && (
        <Tabs
          value={mode}
          onChange={(_, next) => {
            setMode(next)
            setQueued(false)
          }}
          variant="scrollable"
          scrollButtons="auto"
          indicatorColor="primary"
          textColor="primary"
        >
          {Object.entries(modes).map(([key, Icon]) => (
            <Tab key={key} icon={<Icon />} label={t(key)} value={key} />
          ))}
        </Tabs>
      )}
      {admin && !radio && status !== null && !status?.connected && (
        <p role="alert">
          {t(
            status === false
              ? 'missing'
              : status.connected === null
                ? 'unreachable'
                : 'offline',
          )}{' '}
          <Button
            color="primary"
            onClick={async () => {
              if (status) await call('reconnect').catch(() => setStatus(false))
              setRetry((value) => value + 1)
            }}
          >
            {t('retry')}
          </Button>
        </p>
      )}
      {downloads && (
        <>
          {queued && <p role="status">{t('queued')}</p>}
          <Activity rows={rows} status={status} />
        </>
      )}
      {(admin ? ['search', 'radio'] : ['search']).map((key) => {
        const isRadio = key === 'radio'
        const query = isRadio ? search.seed : search.query
        return (
          <div key={key} hidden={mode !== key}>
            <section className={query ? 'crate-search-bar' : 'crate-search'}>
              {!query && <h1>{t(key)}</h1>}
              {!query && (
                <p>{t(isRadio ? 'radioIntro' : admin ? 'intro' : 'hint')}</p>
              )}
              <SearchBox
                initial={query}
                radio={isRadio}
                onSearch={(text) => {
                  if (!isRadio)
                    history.replace('/discover?q=' + encodeURIComponent(text))
                  setSearch({
                    ...search,
                    [isRadio ? 'seed' : 'query']: text,
                    [key + 'Version']: search[key + 'Version'] + 1,
                  })
                }}
              />
              {isRadio && (
                <Button
                  color="primary"
                  href="http://127.0.0.1:4834"
                  target="_blank"
                  rel="noreferrer"
                >
                  {t('setup')}
                </Button>
              )}
            </section>
            {query && (
              <Results
                key={[search[key + 'Version'], libraries].join('-')}
                admin={admin}
                connected={status?.connected}
                radio={isRadio}
                query={query}
                onQueued={() => {
                  setMode('downloads')
                  setQueued(true)
                }}
              />
            )}
          </div>
        )
      })}
    </main>
  )
}
export default Discover
