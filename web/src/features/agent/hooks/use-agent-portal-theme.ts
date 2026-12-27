/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useEffect } from 'react'

import { useTheme } from '@/context/theme-provider'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  buildPrimaryColorVariables,
  CONTROLLED_PORTAL_CSS_VARS,
} from '../lib/portal-theme'

function clearControlledPortalVars() {
  if (typeof document === 'undefined' || !document.body) return
  for (const name of CONTROLLED_PORTAL_CSS_VARS) {
    document.body.style.removeProperty(name)
  }
}

/**
 * Dynamically injects and cleans up controlled CSS custom properties for an
 * agent subdomain's optional custom primary color. Baseline preset, radius,
 * and color mode defaults are handled by ThemeProvider & ThemeCustomizationProvider
 * so customer localStorage preferences and Reset behavior stay synchronized.
 */
export function useAgentPortalTheme(): void {
  const agentSite = useSystemConfigStore((s) => s.config.agentSite)
  const { resolvedTheme } = useTheme()

  const primaryColor = agentSite?.portal_config?.theme?.primary_color ?? ''

  useEffect(() => {
    if (typeof document === 'undefined' || !document.body) return
    if (!agentSite || !primaryColor) {
      clearControlledPortalVars()
      return
    }

    const vars = buildPrimaryColorVariables(
      primaryColor,
      resolvedTheme === 'dark'
    )
    if (!vars) {
      clearControlledPortalVars()
      return
    }

    for (const [name, value] of Object.entries(vars)) {
      document.body.style.setProperty(name, value)
    }

    return () => {
      clearControlledPortalVars()
    }
  }, [agentSite, primaryColor, resolvedTheme])
}

export function AgentPortalThemeSync() {
  useAgentPortalTheme()
  return null
}
