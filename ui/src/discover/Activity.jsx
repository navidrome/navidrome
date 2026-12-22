import { useTranslate } from 'react-admin'
import { formatBytes, formatDuration } from '../utils'

const Activity = ({ rows, status }) => {
  const t = useTranslate()
  const disk = status?.storage
  return (
    <>
      {disk && (
        <section>
          <h2>{t('crate.storage')}</h2>
          <p>
            {t(
              'crate.usage',
              Object.fromEntries(
                Object.entries(disk).map(([key, value]) => [
                  key,
                  formatBytes(value, 1),
                ]),
              ),
            )}
          </p>
        </section>
      )}
      {[
        [rows, 'transfers'],
        [status?.imports, 'imports'],
      ].map(([items, key]) => (
        <section key={key}>
          <h2>{t('crate.' + key)}</h2>
          {items === false && <p role="alert">{t('crate.unreachable')}</p>}
          {items?.length === 0 && <p>{t('crate.empty')}</p>}
          {items &&
            items.map((item, index) => (
              <div className="crate-row" key={index}>
                <div>
                  <strong>{item.title}</strong>
                  <small>
                    {key === 'imports'
                      ? t('crate.' + item.state)
                      : [
                          item.state,
                          formatBytes(item.size),
                          item.speed > 0 && formatBytes(item.speed, 1) + '/s',
                          item.eta &&
                            t('crate.eta', { time: formatDuration(item.eta) }),
                        ]
                          .filter(Boolean)
                          .join(' · ')}
                  </small>
                </div>
                {key === 'transfers' && (
                  <label>
                    {Math.round(item.progress)}%{' '}
                    <progress
                      aria-label={item.title}
                      value={item.progress}
                      max="100"
                    />
                  </label>
                )}
              </div>
            ))}
        </section>
      ))}
    </>
  )
}
export default Activity
