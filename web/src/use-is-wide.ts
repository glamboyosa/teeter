import { useCallback, useSyncExternalStore } from 'react'

export const useIsWide = (pixels = 1024) => {
  const query = `(min-width: ${pixels}px)`
  const subscribe = useCallback(
    (onChange: () => void) => {
      const wide = window.matchMedia(query)
      wide.addEventListener('change', onChange)
      return () => wide.removeEventListener('change', onChange)
    },
    [query],
  )
  return useSyncExternalStore(
    subscribe,
    () => window.matchMedia(query).matches,
    () => true, // the landing page is rendered once without a window
  )
}
