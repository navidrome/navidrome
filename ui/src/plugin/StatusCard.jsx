import React from 'react'
import PropTypes from 'prop-types'
import { Box, Card, CardContent, Typography } from '@material-ui/core'
import ResetDataButton from './ResetDataButton'
import ToggleEnabledSwitch from './ToggleEnabledSwitch'

export const StatusCard = ({ classes, translate, manifest }) => {
  return (
    <Card className={classes.section}>
      <CardContent>
        <Typography variant="h6" className={classes.sectionTitle}>
          {translate('resources.plugin.sections.status')}
        </Typography>
        <Box
          display="flex"
          flexWrap="wrap"
          alignItems="center"
          justifyContent="space-between"
        >
          <ToggleEnabledSwitch showLabel size="medium" manifest={manifest} />
          <ResetDataButton manifest={manifest} />
        </Box>
      </CardContent>
    </Card>
  )
}

StatusCard.propTypes = {
  classes: PropTypes.object.isRequired,
  translate: PropTypes.func.isRequired,
  manifest: PropTypes.object,
}
