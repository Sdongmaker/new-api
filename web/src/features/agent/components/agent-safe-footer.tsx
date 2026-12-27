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
import { useMemo } from 'react'

import { cn } from '@/lib/utils'

import { sanitizeAgentFooterHtml } from '../lib/helpers'

interface AgentSafeFooterProps {
  html?: string | null
  className?: string
}

/**
 * Renders agent white-label footer HTML with a strict client-side allowlist
 * (plain text, basic emphasis, and safe https/mailto links only).
 * Deliberately never delegates to `HtmlContent variant="embedded"` so <style>
 * and <iframe> tags cannot slip through even if backend config is tampered.
 */
export function AgentSafeFooter(props: AgentSafeFooterProps) {
  const sanitized = useMemo(
    () => sanitizeAgentFooterHtml(props.html ?? ''),
    [props.html]
  )

  if (!sanitized) return null

  return (
    <div
      data-slot='agent-safe-footer'
      className={cn(
        'text-muted-foreground text-sm [&_a]:underline [&_a]:underline-offset-4 [&_a:hover]:text-foreground',
        props.className
      )}
      // eslint-disable-next-line react/no-danger -- strictly sanitized via sanitizeAgentFooterHtml allowlist
      dangerouslySetInnerHTML={{ __html: sanitized }}
    />
  )
}
