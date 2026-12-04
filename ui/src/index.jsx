window.global = window // fix "global is not defined" error in react-image-lightbox

import ReactDOM from 'react-dom'
import './index.css'
import App from './App'
import { applySimpleMobileDomHint } from './layout/simpleMobile'
import { bindShellPressFeedback } from './layout/simpleMobileShell'
import { registerSW } from 'virtual:pwa-register'

applySimpleMobileDomHint()
bindShellPressFeedback()
registerSW({ immediate: true })

ReactDOM.render(<App />, document.getElementById('root'))
