import subsonic from '../subsonic'

// reloadStaleSource loads the current song again when its URL has the token of an old password.
// wasPlaying comes from the player: some browsers set audio.paused before they report the error.
export const reloadStaleSource = (audio, wasPlaying) => {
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
  if (wasPlaying) {
    audio.play().catch(() => {})
  }
}
