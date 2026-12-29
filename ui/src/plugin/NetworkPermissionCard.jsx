import React from 'react'
import {
  Card,
  CardContent,
  Typography,
  Box,
  FormControlLabel,
  Switch,
  TextField,
} from '@material-ui/core'
import { useTranslate } from 'react-admin'
import PropTypes from 'prop-types'

export const NetworkPermissionCard = ({
  manifest,
  classes,
  restrictHosts,
  allowedHosts,
  onRestrictHostsChange,
  onAllowedHostsChange,
}) => {
  const translate = useTranslate()
  const permissions = [
    manifest?.permissions?.http,
    manifest?.permissions?.websocket,
  ].filter(Boolean)

  if (permissions.length === 0) {
    return null
  }

  const reasons = new Set(permissions.map((p) => p.reason).filter(Boolean))
  const requiredHosts = new Set(
    permissions.flatMap((p) => p.requiredHosts || []),
  )

  return (
    <Card className={classes.section}>
      <CardContent>
        <Typography variant="h6" className={classes.sectionTitle}>
          {translate('resources.plugin.sections.networkPermission')}
        </Typography>

        {[...reasons].map((reason) => (
          <Typography
            key={reason}
            variant="body2"
            color="textSecondary"
            gutterBottom
          >
            {translate('resources.plugin.messages.permissionReason')}: {reason}
          </Typography>
        ))}

        {requiredHosts.size > 0 && (
          <Typography variant="body2" color="textSecondary" gutterBottom>
            {translate('resources.plugin.messages.requiredHosts')}:{' '}
            {[...requiredHosts].join(', ')}
          </Typography>
        )}

        <Box mb={2}>
          <FormControlLabel
            control={
              <Switch
                checked={restrictHosts}
                onChange={(event) =>
                  onRestrictHostsChange(event.target.checked)
                }
                color="primary"
              />
            }
            label={translate('resources.plugin.fields.restrictHosts')}
          />
          <Typography variant="body2" color="textSecondary">
            {translate('resources.plugin.messages.restrictHostsHelp')}
          </Typography>
        </Box>

        <TextField
          id="plugin-allowed-hosts"
          label={translate('resources.plugin.fields.allowedHosts')}
          value={allowedHosts}
          onChange={(event) => onAllowedHostsChange(event.target.value)}
          disabled={!restrictHosts}
          variant="outlined"
          multiline
          minRows={3}
          fullWidth
        />
      </CardContent>
    </Card>
  )
}

NetworkPermissionCard.propTypes = {
  manifest: PropTypes.object,
  classes: PropTypes.object.isRequired,
  restrictHosts: PropTypes.bool.isRequired,
  allowedHosts: PropTypes.string.isRequired,
  onRestrictHostsChange: PropTypes.func.isRequired,
  onAllowedHostsChange: PropTypes.func.isRequired,
}
