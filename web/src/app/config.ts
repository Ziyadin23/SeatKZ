import { createContext, useContext } from 'react'
import type { Config } from '../api/client'

export const ConfigContext = createContext<Config | null>(null)

/** Always there below the config gate, so pages never handle its absence. */
export function useConfig(): Config {
  const config = useContext(ConfigContext)
  if (!config) throw new Error('useConfig outside the config gate')
  return config
}
