import { useCallback, useEffect, useRef, useState } from 'react'
import { apiClient } from '../lib/api'

interface VersionCheckResult {
  isUpdateAvailable: boolean
  reload: () => void
}

const POLL_INTERVAL = 60_000

export function useVersionCheck(): VersionCheckResult {
  const [isUpdateAvailable, setIsUpdateAvailable] = useState(false)
  const initialHashRef = useRef<string | null>(null)

  useEffect(() => {
    let cancelled = false

    const check = async () => {
      const data = await apiClient.getAppVersion()
      if (cancelled || !data?.hash) return
      if (initialHashRef.current === null) {
        initialHashRef.current = data.hash
        return
      }
      if (data.hash !== initialHashRef.current) {
        setIsUpdateAvailable(true)
      }
    }

    void check()

    const interval = window.setInterval(() => {
      void check()
    }, POLL_INTERVAL)

    const handleVisibility = () => {
      if (document.visibilityState === 'visible') {
        void check()
      }
    }

    document.addEventListener('visibilitychange', handleVisibility)

    return () => {
      cancelled = true
      window.clearInterval(interval)
      document.removeEventListener('visibilitychange', handleVisibility)
    }
  }, [])

  const reload = useCallback(() => {
    window.location.reload()
  }, [])

  return { isUpdateAvailable, reload }
}
