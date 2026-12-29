import { jwtDecode } from 'jwt-decode'
import md5 from 'blueimp-md5'
import { baseUrl } from './utils'
import config from './config'

const LOGGED_OUT_KEY = 'logged-out'

// config sent from server may contain authentication info: `auth` when the user is authenticated by a
// reverse proxy request header, `session` when a plugin login just finished
const pageAuth = config.auth || config.session
if (pageAuth) {
  try {
    storeAuthenticationInfo(pageAuth)
  } catch (e) {
    // eslint-disable-next-line no-console
    console.log(e)
  }
}

function storeAuthenticationInfo(authInfo) {
  localStorage.removeItem(LOGGED_OUT_KEY)
  authInfo.token && localStorage.setItem('token', authInfo.token)
  localStorage.setItem('userId', authInfo.id)
  localStorage.setItem('name', authInfo.name)
  localStorage.setItem('username', authInfo.username)
  authInfo.avatar && localStorage.setItem('avatar', authInfo.avatar)
  localStorage.setItem('role', authInfo.isAdmin ? 'admin' : 'regular')
  localStorage.setItem('subsonic-salt', authInfo.subsonicSalt)
  localStorage.setItem('subsonic-token', authInfo.subsonicToken)
  localStorage.setItem('is-authenticated', 'true')
}

// Tells a logout from an expired session, in every tab: a redirect to the provider would undo the logout
export const rememberLogout = () => localStorage.setItem(LOGGED_OUT_KEY, 'true')

export const hasLoggedOut = () =>
  localStorage.getItem(LOGGED_OUT_KEY) === 'true'

// updateSubsonicToken is for a password change: the token is a hash of the password.
export const updateSubsonicToken = (password) => {
  const salt = localStorage.getItem('subsonic-salt')
  localStorage.setItem('subsonic-token', md5(password + salt))
}

const isNetworkError = (error) => {
  const msg = error?.message || ''
  return (
    msg === 'Failed to fetch' ||
    msg === 'Load failed' ||
    msg.includes('NetworkError')
  )
}

const authProvider = {
  login: ({ username, password }) => {
    let url = baseUrl('/auth/login')
    if (config.firstTime) {
      url = baseUrl('/auth/createAdmin')
    }
    const request = new Request(url, {
      method: 'POST',
      body: JSON.stringify({ username, password }),
      headers: new Headers({ 'Content-Type': 'application/json' }),
    })
    return fetch(request)
      .then((response) => {
        if (response.status < 200 || response.status >= 300) {
          throw new Error(response.statusText)
        }
        return response.json()
      })
      .then((response) => {
        jwtDecode(response.token) // Validate token
        storeAuthenticationInfo(response)
        // Avoid "going to create admin" dialog after logout/login without a refresh
        config.firstTime = false
        return response
      })
      .catch((error) => {
        if (isNetworkError(error)) {
          throw new Error('errors.network_error')
        }

        throw new Error(error)
      })
  },

  logout: () => {
    removeItems()
    // Only proxy-authenticated sessions go to the IdP; others (e.g. direct LAN access) get the login form
    if (config.extAuthLogoutURL && config.auth) {
      window.location.href = config.extAuthLogoutURL
      return Promise.resolve(false)
    }
    return Promise.resolve()
  },

  checkAuth: () =>
    localStorage.getItem('is-authenticated')
      ? Promise.resolve()
      : Promise.reject(),

  checkError: (error) => {
    if (error?.status === 401) {
      removeItems()
      return Promise.reject()
    }
    if (config.extAuthLogoutURL && config.auth && isNetworkError(error)) {
      const now = Date.now()
      const lastReload =
        Number(sessionStorage.getItem('ext-auth-reload-ts')) || 0
      if (now - lastReload > 30000) {
        sessionStorage.setItem('ext-auth-reload-ts', String(now))
        removeItems()
        window.location.reload()
        return new Promise(() => {})
      }
    }
    return Promise.resolve()
  },

  getPermissions: () => {
    const role = localStorage.getItem('role')
    return role ? Promise.resolve(role) : Promise.reject()
  },

  getIdentity: () => {
    return Promise.resolve({
      id: localStorage.getItem('username'),
      fullName: localStorage.getItem('name'),
      avatar: localStorage.getItem('avatar'),
    })
  },
}

const removeItems = () => {
  localStorage.removeItem('token')
  localStorage.removeItem('userId')
  localStorage.removeItem('name')
  localStorage.removeItem('username')
  localStorage.removeItem('avatar')
  localStorage.removeItem('role')
  localStorage.removeItem('subsonic-salt')
  localStorage.removeItem('subsonic-token')
  localStorage.removeItem('is-authenticated')
}

export default authProvider
