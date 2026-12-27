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
import DOMPurify from 'dompurify'
import { Marked, Renderer, type Tokens } from 'marked'

const ALLOWED_TAGS = [
  'p',
  'br',
  'strong',
  'em',
  'del',
  'code',
  'pre',
  'ul',
  'ol',
  'li',
  'blockquote',
  'h1',
  'h2',
  'h3',
  'h4',
  'hr',
  'a',
]

const FORBID_TAGS = [
  'img',
  'svg',
  'style',
  'iframe',
  'script',
  'form',
  'input',
  'textarea',
  'select',
  'button',
  'object',
  'embed',
  'math',
  'link',
  'meta',
  'base',
  'audio',
  'video',
  'source',
]

function escapeHtml(value: string): string {
  return value
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;')
}

function isSafeMarkdownHref(rawHref: string): boolean {
  const val = rawHref.trim()
  if (!val || val.startsWith('//')) return false
  try {
    const parsed = new URL(val)
    if (parsed.protocol === 'https:') {
      return parsed.hostname.length > 0
    }
    if (parsed.protocol === 'mailto:') {
      return parsed.pathname.trim().length > 0
    }
    return false
  } catch {
    return false
  }
}

const safeRenderer = new Renderer()
// Disable raw HTML passthrough in Markdown tokens completely.
safeRenderer.html = (token: Tokens.HTML | Tokens.Tag): string =>
  escapeHtml(token.raw ?? token.text ?? '')
// Disallow inline Markdown images (prevents tracking pixels & external image abuse).
safeRenderer.image = (token: Tokens.Image): string =>
  escapeHtml(token.text ?? '')

const safeMarked = new Marked({
  async: false,
  gfm: true,
  breaks: false,
  renderer: safeRenderer,
})

export function renderAgentSafeMarkdown(
  markdown: string,
  breaks = false
): string {
  const trimmed = markdown.trim()
  if (!trimmed) return ''

  const parsed = safeMarked.parse(trimmed, {
    async: false,
    gfm: true,
    breaks,
  }) as string

  const sanitized = DOMPurify.sanitize(parsed, {
    ALLOWED_TAGS,
    ALLOWED_ATTR: ['href', 'target', 'rel'],
    ALLOWED_URI_REGEXP: /^(?:https:|mailto:)/i,
    FORBID_TAGS,
    FORBID_ATTR: ['style', 'onerror', 'onload', 'onclick', 'srcdoc'],
  })

  if (typeof document === 'undefined') {
    return sanitized
  }

  const template = document.createElement('template')
  template.innerHTML = sanitized
  template.content.querySelectorAll('a').forEach((link) => {
    const href = link.getAttribute('href')?.trim() ?? ''
    if (!isSafeMarkdownHref(href)) {
      link.removeAttribute('href')
      link.removeAttribute('target')
      link.removeAttribute('rel')
      return
    }
    link.setAttribute('target', '_blank')
    link.setAttribute('rel', 'noopener noreferrer')
  })
  return template.innerHTML
}
