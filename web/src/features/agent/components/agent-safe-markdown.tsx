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

import { renderAgentSafeMarkdown } from '../lib/safe-markdown'

interface AgentSafeMarkdownProps {
  content: string
  breaks?: boolean
  className?: string
}

/**
 * Strict allowlist Markdown renderer for non-root agent tenant content
 * (subdomain notices and about pages). Blocks raw HTML, SVG, style, iframe,
 * script, and image tags, and restricts links to https:/mailto: with noopener.
 */
export function AgentSafeMarkdown(props: AgentSafeMarkdownProps) {
  const html = useMemo(
    () => renderAgentSafeMarkdown(props.content, props.breaks),
    [props.breaks, props.content]
  )

  if (!html) return null

  return (
    <div
      data-slot='agent-safe-markdown'
      className={cn(
        'prose prose-sm dark:prose-invert max-w-none',
        '[&_h1]:mt-4 [&_h1]:mb-2 [&_h1]:text-xl [&_h1]:font-semibold',
        '[&_h2]:mt-4 [&_h2]:mb-2 [&_h2]:text-lg [&_h2]:font-semibold',
        '[&_h3]:mt-3 [&_h3]:mb-1.5 [&_h3]:text-base [&_h3]:font-semibold',
        '[&_h4]:mt-3 [&_h4]:mb-1.5 [&_h4]:font-semibold',
        '[&_p]:my-2 [&_p]:leading-relaxed [&_strong]:font-semibold [&_em]:italic',
        '[&_a]:text-primary [&_a]:underline hover:[&_a]:text-primary/80',
        '[&_ol]:my-2 [&_ul]:my-2 [&_ol]:list-decimal [&_ul]:list-disc [&_ol]:pl-5 [&_ul]:pl-5 [&_li]:my-1',
        '[&_blockquote]:my-3 [&_blockquote]:border-l-2 [&_blockquote]:border-primary [&_blockquote]:bg-muted/50 [&_blockquote]:py-1 [&_blockquote]:pl-4',
        '[&_code]:rounded [&_code]:bg-muted [&_code]:px-1 [&_code]:py-0.5 [&_code]:font-mono',
        '[&_pre]:my-3 [&_pre]:overflow-x-auto [&_pre]:rounded-md [&_pre]:border [&_pre]:bg-muted [&_pre]:p-3',
        '[&_pre_code]:bg-transparent [&_pre_code]:p-0 [&_pre_code]:text-sm',
        '[&_hr]:my-4',
        '[&>*:first-child]:mt-0 [&>*:last-child]:mb-0',
        props.className
      )}
      // eslint-disable-next-line react/no-danger -- strictly sanitized via renderAgentSafeMarkdown allowlist
      dangerouslySetInnerHTML={{ __html: html }}
    />
  )
}
