import React from 'react'
import { Card, CardContent, Typography, TextField } from '@material-ui/core'
import { useTranslate } from 'react-admin'
import PropTypes from 'prop-types'

// The server's default when the manifest sets no maxSize
const defaultRequestedSize = '1MiB'

export const SQLitePermissionCard = ({
  manifest,
  classes,
  maxSize,
  onMaxSizeChange,
}) => {
  const translate = useTranslate()
  const permission = manifest?.permissions?.sqlite

  if (!permission) {
    return null
  }

  return (
    <Card className={classes.section}>
      <CardContent>
        <Typography variant="h6" className={classes.sectionTitle}>
          {translate('resources.plugin.sections.sqlitePermission')}
        </Typography>

        {permission.reason && (
          <Typography variant="body2" color="textSecondary" gutterBottom>
            {translate('resources.plugin.messages.permissionReason')}:{' '}
            {permission.reason}
          </Typography>
        )}

        <Typography variant="body2" color="textSecondary" gutterBottom>
          {translate('resources.plugin.messages.sqliteRequestedSize')}:{' '}
          {permission.maxSize || defaultRequestedSize}
        </Typography>

        <TextField
          id="plugin-sqlite-max-size"
          label={translate('resources.plugin.fields.sqliteMaxSize')}
          helperText={translate('resources.plugin.messages.sqliteMaxSizeHelp')}
          value={maxSize}
          onChange={(event) => onMaxSizeChange(event.target.value)}
          variant="outlined"
          margin="normal"
          fullWidth
        />
      </CardContent>
    </Card>
  )
}

SQLitePermissionCard.propTypes = {
  manifest: PropTypes.object,
  classes: PropTypes.object.isRequired,
  maxSize: PropTypes.string.isRequired,
  onMaxSizeChange: PropTypes.func.isRequired,
}
