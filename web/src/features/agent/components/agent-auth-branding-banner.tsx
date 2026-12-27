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
import { Bookmark } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { useStatus } from '@/hooks/use-status'
import { useSystemConfigStore } from '@/stores/system-config-store'

/**
 * Renders the agent subdomain's custom login headline and subtitle as plain JSX text
 * above the auth form heading. Renders nothing on the primary site or when unconfigured.
 */
export function AgentAuthBrandingBanner() {
  const agentSite = useSystemConfigStore((s) => s.config.agentSite)
  const headline = agentSite?.portal_config?.branding?.login_headline?.trim()
  const subtitle = agentSite?.portal_config?.branding?.login_subtitle?.trim()

  if (!agentSite || (!headline && !subtitle)) {
    return null
  }

  return (
    <div
      data-slot='agent-auth-branding-banner'
      className='bg-muted/40 border-border/60 space-y-1 rounded-xl border px-4 py-3 text-center sm:text-left'
    >
      {headline && (
        <p className='text-foreground text-sm font-semibold tracking-tight'>
          {headline}
        </p>
      )}
      {subtitle && (
        <p className='text-muted-foreground text-xs leading-relaxed'>
          {subtitle}
        </p>
      )}
    </div>
  )
}

/**
 * Gentle one-line bookmark reminder on agent subdomains so customers don't
 * accidentally navigate to the primary platform site on future visits.
 */
export function AgentSubdomainBookmarkTip() {
  const { t } = useTranslation()
  const agentSite = useSystemConfigStore((s) => s.config.agentSite)
  const { status } = useStatus()

  if (!agentSite) {
    return null
  }

  const siteUrl =
    (status?.server_address as string | undefined)?.trim().replace(/\/+$/, '') ||
    (typeof window !== 'undefined' ? window.location.origin : '')

  if (!siteUrl) {
    return null
  }

  return (
    <p
      data-slot='agent-subdomain-bookmark-tip'
      className='text-muted-foreground flex items-center justify-center gap-1.5 text-center text-xs sm:justify-start sm:text-left'
    >
      <Bookmark className='size-3.5 shrink-0' aria-hidden='true' />
      <span>
        {t('Tip: Bookmark {{url}} for quick access next time.', {
          url: siteUrl,
          interpolation: { escapeValue: false },
        })}
      </span>
    </p>
  )
}
