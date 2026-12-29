import config from './config'

const STORAGE_KEY = 'login-return-path'

// A plugin login leaves the app, which loses the router state with the page to return to
export const saveReturnPath = ({ nextPathname = '/', nextSearch = '' } = {}) =>
  sessionStorage.setItem(STORAGE_KEY, nextPathname + nextSearch)

// Call it before creating the router history. A refused login is restored too, so a retry keeps the page
export const restoreReturnPath = () => {
  const path = sessionStorage.getItem(STORAGE_KEY)
  sessionStorage.removeItem(STORAGE_KEY)
  if (path && (config.session || config.loginError)) {
    window.history.replaceState(null, '', `#${path}`)
  }
}
