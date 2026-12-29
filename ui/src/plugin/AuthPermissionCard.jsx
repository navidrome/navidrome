import React from 'react'
import {
  Card,
  CardContent,
  Typography,
  Box,
  FormControlLabel,
  Switch,
} from '@material-ui/core'
import { useTranslate } from 'react-admin'
import PropTypes from 'prop-types'

export const AuthPermissionCard = ({
  manifest,
  classes,
  allUsers,
  linkByUsername,
  createUsers,
  onLinkByUsernameChange,
  onCreateUsersChange,
}) => {
  const translate = useTranslate()
  const authPermission = manifest?.permissions?.auth

  if (!authPermission) {
    return null
  }

  return (
    <Card className={classes.section}>
      <CardContent>
        <Typography variant="h6" className={classes.sectionTitle}>
          {translate('resources.plugin.sections.authPermission')}
        </Typography>

        {authPermission.reason && (
          <Typography variant="body2" color="textSecondary" gutterBottom>
            {translate('resources.plugin.messages.permissionReason')}:{' '}
            {authPermission.reason}
          </Typography>
        )}

        <Box mb={2}>
          <FormControlLabel
            control={
              <Switch
                checked={linkByUsername}
                onChange={(event) =>
                  onLinkByUsernameChange(event.target.checked)
                }
                color="primary"
              />
            }
            label={translate('resources.plugin.fields.linkByUsername')}
          />
          <Typography variant="body2" color="textSecondary">
            {translate('resources.plugin.messages.linkByUsernameHelp')}
          </Typography>
        </Box>

        <Box mb={2}>
          <FormControlLabel
            control={
              <Switch
                checked={createUsers && allUsers}
                onChange={(event) => onCreateUsersChange(event.target.checked)}
                disabled={!allUsers}
                color="primary"
              />
            }
            label={translate('resources.plugin.fields.createUsers')}
          />
          <Typography variant="body2" color="textSecondary">
            {translate('resources.plugin.messages.createUsersHelp')}
          </Typography>
        </Box>
      </CardContent>
    </Card>
  )
}

AuthPermissionCard.propTypes = {
  manifest: PropTypes.object,
  classes: PropTypes.object.isRequired,
  allUsers: PropTypes.bool.isRequired,
  linkByUsername: PropTypes.bool.isRequired,
  createUsers: PropTypes.bool.isRequired,
  onLinkByUsernameChange: PropTypes.func.isRequired,
  onCreateUsersChange: PropTypes.func.isRequired,
}
