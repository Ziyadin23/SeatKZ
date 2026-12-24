import { createContext, useContext } from 'react'
import type { Config } from '../api/client'
import { zoneToCalculateWith } from '../lib/time'

/**
 * The config as pages get it. `timezone` is the zone to calculate with, which on a phone with old
 * zone data isn't the one the server named. `cityZone` is the named one, for saying which city.
 */
type PageConfig = Config & { cityZone: string }

/** `receivedAt`: the server's offset is compared with the browser's for the moment it was said. */
export const forThisBrowser = (config: Config, receivedAt: number): PageConfig => ({
  ...config,
  timezone: zoneToCalculateWith(config.timezone, config.utcOffsetMinutes, receivedAt),
  cityZone: config.timezone,
})

export const ConfigContext = createContext<PageConfig | null>(null)

/** Always there below the config gate, so pages never handle its absence. */
export function useConfig(): PageConfig {
  const config = useContext(ConfigContext)
  if (!config) throw new Error('useConfig outside the config gate')
  return config
}
