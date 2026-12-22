import albumLists from '../album/albumLists'

export const resourceDefaultViews = ['artist', 'song', 'playlist', 'radio']

export const isResourceDefaultView = (defaultView) =>
  defaultView === 'home' || resourceDefaultViews.includes(defaultView)

export const getDefaultViewChoices = (translate) => [
  { id: 'home', name: translate('crate.home') },
  ...Object.keys(albumLists).map((type) => ({
    id: type,
    name: translate(`resources.album.lists.${type}`),
  })),
  ...resourceDefaultViews.map((resource) => ({
    id: resource,
    name: translate(`resources.${resource}.name`, { smart_count: 2 }),
  })),
]

export const getStoredDefaultView = () =>
  localStorage.getItem('defaultView') || 'home'
