import PropTypes from 'prop-types'
import React from 'react'
import { useGetOne, usePermissions, useRecordContext } from 'react-admin'
import config from '../config'

export const PathField = (props) => {
  const record = useRecordContext(props)
  const { permissions } = usePermissions()
  const isAdmin = permissions === 'admin'
  const { data: library } = useGetOne('library', record.libraryId, {
    enabled: isAdmin,
  })
  let path = isAdmin ? library?.path : ''

  if (path && path.endsWith(config.separator)) {
    path = `${path}${record.path}`
  } else {
    path = path ? `${path}${config.separator}${record.path}` : record.path
  }

  return <span>{path}</span>
}

PathField.propTypes = {
  record: PropTypes.object,
}
