import { useDrag } from 'react-dnd'
import { DraggableTypes } from '../consts'

export const useAlbumDrag = (id) => {
  const [, dragAlbumRef] = useDrag(
    () => ({
      type: DraggableTypes.ALBUM,
      item: { albumIds: [id] },
      options: { dropEffect: 'copy' },
    }),
    [id],
  )
  return dragAlbumRef
}
