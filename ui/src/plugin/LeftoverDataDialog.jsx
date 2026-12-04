import React from 'react'
import PropTypes from 'prop-types'
import { useTranslate } from 'react-admin'
import {
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
} from '@material-ui/core'

const stopPropagation = (e) => e.stopPropagation()

const LeftoverDataDialog = ({ open, id, onClose, onKeep, onStartFresh }) => {
  const translate = useTranslate()

  return (
    <Dialog
      open={open}
      onClose={onClose}
      // React events bubble through the portal, up to the list row's click handler
      onClick={stopPropagation}
      aria-labelledby="leftover-data-dialog-title"
    >
      <DialogTitle id="leftover-data-dialog-title">
        {translate('resources.plugin.messages.leftoverDataTitle')}
      </DialogTitle>
      <DialogContent>
        <DialogContentText>
          {translate('resources.plugin.messages.leftoverDataContent', { id })}
        </DialogContentText>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{translate('ra.action.cancel')}</Button>
        <Button onClick={onStartFresh}>
          {translate('resources.plugin.actions.startFresh')}
        </Button>
        <Button onClick={onKeep} color="primary">
          {translate('resources.plugin.actions.keepData')}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

LeftoverDataDialog.propTypes = {
  open: PropTypes.bool.isRequired,
  id: PropTypes.string,
  onClose: PropTypes.func.isRequired,
  onKeep: PropTypes.func.isRequired,
  onStartFresh: PropTypes.func.isRequired,
}

export default LeftoverDataDialog
