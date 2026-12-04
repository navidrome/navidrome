import React from 'react'
import PropTypes from 'prop-types'
import { useTranslate } from 'react-admin'
import Button from '@material-ui/core/Button'
import CardActions from '@material-ui/core/CardActions'
import config from '../config'
import { baseUrl } from '../utils'

const OIDCLoginButton = ({ className }) => {
  const translate = useTranslate()
  return config.oidcEnabled ? (
    <CardActions className={className}>
      <Button
        variant="outlined"
        color="primary"
        href={baseUrl('/auth/oidc/login')}
        fullWidth
      >
        {config.oidcButtonText || translate('ra.auth.sign_in_sso')}
      </Button>
    </CardActions>
  ) : null
}

OIDCLoginButton.propTypes = {
  className: PropTypes.string,
}

export default OIDCLoginButton
