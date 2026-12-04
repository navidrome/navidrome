import React, { useCallback, useState } from 'react'
import PropTypes from 'prop-types'
import {
  Button,
  Confirm,
  useNotify,
  useRecordContext,
  useRefresh,
  useTranslate,
} from 'react-admin'
import { Tooltip } from '@material-ui/core'
import { MdDeleteForever } from 'react-icons/md'
import { useDirectDataProvider } from '../dataProvider'

const DATA_PERMISSIONS = ['kvstore', 'storage', 'taskqueue']

const ResetDataButton = ({ manifest = null }) => {
  const record = useRecordContext()
  const dataProvider = useDirectDataProvider()
  const notify = useNotify()
  const refresh = useRefresh()
  const translate = useTranslate()
  const [open, setOpen] = useState(false)
  const [loading, setLoading] = useState(false)

  const handleConfirm = useCallback(() => {
    setLoading(true)
    dataProvider
      .resetPluginData(record.id)
      .then(() =>
        notify('resources.plugin.notifications.dataReset', { type: 'info' }),
      )
      .catch(() =>
        notify('resources.plugin.notifications.resetDataError', {
          type: 'warning',
        }),
      )
      .finally(() => {
        setLoading(false)
        setOpen(false)
        refresh()
      })
  }, [dataProvider, notify, record?.id, refresh])

  const storesData = DATA_PERMISSIONS.some((p) => manifest?.permissions?.[p])
  if (!record || !(storesData || record.leftoverData)) {
    return null
  }

  return (
    <>
      <Tooltip
        title={
          record.enabled
            ? translate('resources.plugin.actions.resetDataDisabled')
            : ''
        }
      >
        <span>
          <Button
            onClick={() => setOpen(true)}
            disabled={record.enabled || loading}
            label="resources.plugin.actions.resetData"
          >
            <MdDeleteForever />
          </Button>
        </span>
      </Tooltip>
      <Confirm
        isOpen={open}
        loading={loading}
        title="resources.plugin.messages.resetDataTitle"
        content="resources.plugin.messages.resetDataContent"
        translateOptions={{ id: record.id }}
        confirmColor="warning"
        onConfirm={handleConfirm}
        onClose={() => setOpen(false)}
      />
    </>
  )
}

ResetDataButton.propTypes = {
  manifest: PropTypes.object,
}

export default ResetDataButton
