import subsonic from '../subsonic'

// reloadStaleSource continues the current song when its URL has the token of an old password.
export const reloadStaleSource = (audio) => {
  // The player also reports unhandled rejections of the page as audio errors
  if (!audio.error) {
    return
  }
  const src = audio.getAttribute('src')
  const freshSrc = subsonic.withCurrentCredentials(src)
  if (freshSrc === src) {
    return
  }
  const position = audio.currentTime
  audio.src = freshSrc
  audio.currentTime = position
  audio.play().catch(() => {})
}
