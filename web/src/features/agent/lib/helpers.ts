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

import {
  getServerErrorMessage,
  getServerErrorSources,
  getServerErrorStatus,
} from '@/lib/server-error-message'

import {
  AGENT_STATUS,
  AUDIT_ACTION_LABEL_KEYS,
  AUDIT_ACTOR_ROLE_LABEL_KEYS,
  AUDIT_TARGET_TYPE_LABEL_KEYS,
} from '../constants'
import type { AgentAuditLog, AgentLedger, SelfAgentInfo } from '../types'

const SUBDOMAIN_PREFIX_REGEX = /^[a-z0-9][a-z0-9-]{1,30}[a-z0-9]$/
const DIGITS_ONLY_REGEX = /^\d+$/
const STRICT_DECIMAL_REGEX = /^\d+(?:\.\d+)?$/

export const AGENT_READ_QUERY_MAX_RETRIES = 1

/**
 * Bounded fail-fast retry policy for Agent read queries (at most 1 retry).
 * Skips retries for deterministic 4xx client errors (except 408/429),
 * unavailable agent portals, and Vitest test runs while preventing weak
 * networks from spinning across 4+ retries.
 */
export function shouldRetryAgentReadQuery(
  failureCount: number,
  error: unknown
): boolean {
  if (isAgentSiteUnavailableError(error)) return false
  const mode: string = import.meta.env.MODE
  if (mode === 'test' || failureCount >= AGENT_READ_QUERY_MAX_RETRIES) {
    return false
  }
  const status = getServerErrorStatus(error) ?? 0
  if (status >= 400 && status < 500 && status !== 408 && status !== 429) {
    return false
  }
  return true
}

export function generateIdempotencyKey(prefix = 'ag'): string {
  const cleanPrefix =
    prefix.replaceAll(/[^a-zA-Z0-9_-]/g, '').slice(0, 16) || 'ag'
  if (
    typeof crypto !== 'undefined' &&
    typeof crypto.randomUUID === 'function'
  ) {
    return `${cleanPrefix}-${crypto.randomUUID()}`
  }
  const randomPart = Math.random().toString(36).slice(2, 14)
  return `${cleanPrefix}-${Date.now().toString(36)}-${randomPart}`
}

const NON_EPAY_PAYMENT_METHODS = new Set(['stripe', 'waffo', 'waffo_pancake'])

export function extractRootDomainFromSubdomainUrl(
  subdomainUrl?: string,
  prefix?: string
): string {
  if (!subdomainUrl) return '28.al'
  try {
    const hostname = new URL(subdomainUrl).hostname.toLowerCase()
    const cleanPrefix = (prefix ?? '').trim().toLowerCase()
    if (cleanPrefix && hostname.startsWith(`${cleanPrefix}.`)) {
      return hostname.slice(cleanPrefix.length + 1)
    }
    const dotIdx = hostname.indexOf('.')
    if (dotIdx > 0 && dotIdx < hostname.length - 1) {
      return hostname.slice(dotIdx + 1)
    }
  } catch {
    // Fallback to default root domain when URL is unparseable.
  }
  return '28.al'
}

export function normalizeSubdomainPrefixInput(
  raw: string,
  rootDomain?: string
): { value: string; stripped: boolean } {
  let value = raw.trim().toLowerCase()
  let stripped = false
  const cleanRoot = rootDomain?.trim().toLowerCase().replace(/^\.+/, '')

  const hasScheme = value.startsWith('https://') || value.startsWith('http://')
  const hasRootDomain = Boolean(cleanRoot && value.includes(`.${cleanRoot}`))

  if (hasScheme) {
    stripped = true
    value = value.replace(/^https?:\/\//, '')
  }

  if (hasScheme || hasRootDomain) {
    const delimiterIdx = value.search(/[/?#]/)
    if (delimiterIdx !== -1) {
      stripped = true
      value = value.slice(0, delimiterIdx)
    }
    const colonIdx = value.indexOf(':')
    if (colonIdx !== -1) {
      stripped = true
      value = value.slice(0, colonIdx)
    }
  }

  if (cleanRoot) {
    const suffix = `.${cleanRoot}`
    if (value.endsWith(suffix)) {
      stripped = true
      value = value.slice(0, -suffix.length)
    }
  }

  return { value, stripped }
}

/**
 * Resolve an unambiguous currency symbol for payable amounts in agent/sub-user wallets.
 * Only emits '¥' when the active gateway is unambiguously Epay; gateways whose billing
 * currency is server-configured and omitted from GetTopUpInfo (Waffo, Waffo Pancake,
 * Stripe, or mixed multi-gateway configs without an explicit Epay selection) return ''
 * so we never display the wrong currency symbol.
 */
export function resolveWalletPayableCurrencySymbol(args: {
  paymentMethodType?: string
  enableOnlineTopup?: boolean
  enableStripeTopup?: boolean
  enableWaffoTopup?: boolean
  enableWaffoPancakeTopup?: boolean
}): string {
  const methodType = args.paymentMethodType?.trim().toLowerCase()
  if (methodType) {
    if (NON_EPAY_PAYMENT_METHODS.has(methodType)) {
      return ''
    }
    return args.enableOnlineTopup ? '¥' : ''
  }

  const hasNonEpayGateway = Boolean(
    args.enableStripeTopup ||
      args.enableWaffoTopup ||
      args.enableWaffoPancakeTopup
  )
  if (args.enableOnlineTopup && !hasNonEpayGateway) {
    return '¥'
  }
  return ''
}

export function validateSubdomainPrefix(
  raw: string,
  reservedPrefixes: readonly string[] = []
): { valid: boolean; normalized: string; errorKey?: string } {
  const normalized = raw.trim().toLowerCase()
  if (!normalized) {
    return {
      valid: false,
      normalized,
      errorKey: 'Subdomain prefix is required',
    }
  }
  if (
    !SUBDOMAIN_PREFIX_REGEX.test(normalized) ||
    normalized.includes('--') ||
    DIGITS_ONLY_REGEX.test(normalized)
  ) {
    return {
      valid: false,
      normalized,
      errorKey:
        'Prefix must be 3-32 lowercase letters, digits, or single hyphens, and cannot be all digits',
    }
  }
  if (reservedPrefixes.includes(normalized)) {
    return {
      valid: false,
      normalized,
      errorKey: 'Subdomain prefix is reserved',
    }
  }
  return { valid: true, normalized }
}

export function isSafeHttpsUrl(raw?: string | null): boolean {
  const trimmed = (raw ?? '').trim()
  if (!trimmed) return false
  try {
    const parsed = new URL(trimmed)
    if (parsed.username || parsed.password) return false
    return parsed.protocol === 'https:' && parsed.hostname.length > 0
  } catch {
    return false
  }
}

export function validateHttpsLogoUrl(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return true
  return isSafeHttpsUrl(trimmed)
}

export function parseQuotaFromInput(
  rawValue: string,
  unit: 'usd' | 'quota',
  quotaPerUnit: number
): number | null {
  const trimmed = rawValue.trim()
  if (!trimmed) return null
  if (unit === 'quota') {
    if (!DIGITS_ONLY_REGEX.test(trimmed)) return null
    const num = Number(trimmed)
    if (!Number.isSafeInteger(num) || num < 0) return null
    return num
  }
  if (!STRICT_DECIMAL_REGEX.test(trimmed)) return null
  const num = Number(trimmed)
  if (!Number.isFinite(num) || num < 0) return null
  const safePerUnit = quotaPerUnit > 0 ? quotaPerUnit : 500000
  const quota = Math.round(num * safePerUnit)
  if (!Number.isSafeInteger(quota) || quota < 0) return null
  // Reject non-zero USD inputs that silently round down to 0 quota.
  if (num > 0 && quota === 0) return null
  return quota
}

export function quotaToUsdNumber(quota: number, quotaPerUnit: number): number {
  const safePerUnit = quotaPerUnit > 0 ? quotaPerUnit : 500000
  return quota / safePerUnit
}

export function isPlatformFundingHidden(
  agentInfo?: SelfAgentInfo | null
): boolean {
  return Boolean(agentInfo?.is_agent || agentInfo?.is_sub_user)
}

export function canUseAgentOnlineWallet(
  agentInfo?: SelfAgentInfo | null
): boolean {
  if (!agentInfo) return false
  if (agentInfo.is_agent) {
    const effectiveStatus =
      agentInfo.effective_status ?? agentInfo.agent_status ?? AGENT_STATUS.ACTIVE
    if (effectiveStatus !== AGENT_STATUS.ACTIVE) {
      return false
    }
    const effectiveSelfOnline =
      agentInfo.effective_allow_self_online_topup ??
      agentInfo.allow_self_online_topup
    return effectiveSelfOnline !== false
  }
  if (agentInfo.is_sub_user) {
    return (
      (agentInfo.effective_allow_sub_online_topup ??
        agentInfo.allow_sub_online_topup) === true
    )
  }
  return false
}

export function isAgentSiteUnavailableError(error: unknown): boolean {
  if (getServerErrorStatus(error) !== 404) return false
  return getServerErrorSources(error).some(
    (source) => source.code === 'AGENT_SITE_UNAVAILABLE'
  )
}

export interface AgentServerConflictInfo {
  field?: string
  code?: string
  message: string
}

export function extractAgentServerConflict(
  error: unknown,
  fallbackMessage?: string
): AgentServerConflictInfo | null {
  const sources = getServerErrorSources(error)
  let field: string | undefined
  let code: string | undefined
  for (const source of sources) {
    if (!field && typeof source.field === 'string' && source.field.trim()) {
      field = source.field.trim()
    }
    if (!code && typeof source.code === 'string' && source.code.trim()) {
      code = source.code.trim()
    }
    if (field && code) break
  }
  if (!field && getServerErrorStatus(error) !== 409) {
    return null
  }
  return {
    field,
    code,
    message: getServerErrorMessage(error, fallbackMessage),
  }
}

/**
 * Resolve the preferred API origin (without trailing slash) for a user.
 * Sub-users and agents prioritize their dedicated agent subdomain origin.
 */
export function resolvePreferredAgentOrigin(
  agentInfo?: SelfAgentInfo | null
): string | null {
  const candidate =
    (agentInfo?.is_sub_user ? agentInfo.agent_subdomain_url : undefined) ||
    (agentInfo?.is_agent ? agentInfo.subdomain_url : undefined)
  if (!candidate || !candidate.trim()) return null
  return candidate.trim().replace(/\/+$/, '')
}

export function resolvePreferredAgentApiBaseUrl(
  agentInfo?: SelfAgentInfo | null
): string | null {
  const origin = resolvePreferredAgentOrigin(agentInfo)
  return origin ? `${origin}/v1` : null
}

/**
 * Normalize an API endpoint URL for origin/base deduplication by trimming
 * trailing slashes and an optional trailing `/v1` segment.
 */
export function normalizeApiUrlForCompare(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, '')
  return trimmed.replace(/\/v1$/i, '').toLowerCase()
}

export function extractUrlOrigin(raw: string): string | null {
  try {
    return new URL(raw.trim()).origin.toLowerCase()
  } catch {
    return null
  }
}

function isSafeFooterHref(rawHref: string): boolean {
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

/**
 * Strictly sanitize agent white-label footer HTML as defense-in-depth aligned
 * with backend `service/agent_sanitize.go`. Allows only plain text,
 * `<a>`, `<p>`, `<span>`, `<br>`, `<strong>`, `<em>`, `<small>` and valid
 * `https://` (non-empty host) or `mailto:` (non-empty address) links.
 */
export function sanitizeAgentFooterHtml(rawHtml: string): string {
  const trimmed = rawHtml.trim()
  if (!trimmed) return ''

  const clean = DOMPurify.sanitize(trimmed, {
    ALLOWED_TAGS: ['a', 'p', 'span', 'br', 'strong', 'em', 'small'],
    ALLOWED_ATTR: ['href', 'target', 'rel'],
    ALLOWED_URI_REGEXP: /^(?:https:|mailto:)/i,
    FORBID_TAGS: [
      'style',
      'iframe',
      'script',
      'img',
      'svg',
      'object',
      'embed',
      'form',
      'input',
      'link',
      'meta',
      'base',
      'b',
      'i',
    ],
    FORBID_ATTR: ['style', 'onerror', 'onload', 'onclick', 'srcdoc'],
  })

  if (typeof document === 'undefined') {
    return clean
  }

  const template = document.createElement('template')
  template.innerHTML = clean
  template.content.querySelectorAll('a').forEach((link) => {
    const href = link.getAttribute('href')?.trim() ?? ''
    if (!isSafeFooterHref(href)) {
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

export function escapeCsvCell(value: string | number): string {
  if (typeof value === 'number' && Number.isFinite(value)) {
    return String(value)
  }
  const text = String(value ?? '')
  // Guard against spreadsheet formula injection including leading whitespace or control chars
  const guarded = /^[\s]*[=+\-@]|^[\t\r\n]/.test(text) ? `'${text}` : text
  if (/[",\r\n]/.test(guarded)) {
    return `"${guarded.replaceAll('"', '""')}"`
  }
  return guarded
}

export function buildLedgerCsv(rows: readonly AgentLedger[]): string {
  const headers = [
    'ID',
    'Type',
    'SubUserID',
    'RelatedAgentID',
    'AmountQuota',
    'AgentQuotaBefore',
    'AgentQuotaAfter',
    'SubQuotaBefore',
    'SubQuotaAfter',
    'IdempotencyKey',
    'OperatorRole',
    'RefID',
    'Remark',
    'CreatedAt',
  ]
  const lines = [headers.join(',')]
  for (const row of rows) {
    const isMaskedCounterparty =
      row.type === 'parent_fund' || row.type === 'parent_recall'
    lines.push(
      [
        row.id,
        row.type,
        row.sub_user_id,
        row.related_agent_id ?? 0,
        row.amount,
        row.agent_quota_before,
        row.agent_quota_after,
        isMaskedCounterparty ? '' : row.sub_quota_before,
        isMaskedCounterparty ? '' : row.sub_quota_after,
        row.idempotency_key,
        row.operator_role,
        row.ref_id,
        row.remark,
        row.created_at,
      ]
        .map(escapeCsvCell)
        .join(',')
    )
  }
  return lines.join('\n')
}

export function downloadTextFile(
  filename: string,
  content: string,
  mimeType = 'text/csv;charset=utf-8;'
): void {
  const blob = new Blob([`\uFEFF${content}`], { type: mimeType })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

type TranslateFn = (key: string, options?: Record<string, unknown>) => string

const SUB_TOPUP_REMARK_RE = /^Sub-user online top-up \(([^)]+)\)$/i
const AGENT_TOPUP_REMARK_RE = /^Agent online self top-up \(([^)]+)\)$/i
const SETTLED_PROFITS_REMARK_RE = /^Settled (\d+) profit records$/i

function localizeProviderLabel(provider: string, t: TranslateFn): string {
  const normalized = provider.trim().toLowerCase()
  switch (normalized) {
    case 'epay':
      return t('Epay')
    case 'stripe':
      return t('Stripe')
    case 'waffo':
      return t('Waffo')
    case 'online':
      return t('Online')
    default:
      return provider.trim()
  }
}

export function formatAgentLedgerRemark(
  remark: string | null | undefined,
  t: TranslateFn
): string {
  const trimmed = (remark ?? '').trim()
  if (!trimmed) return '-'
  if (trimmed === 'Initial platform fund upon agent application approval') {
    return t('Initial platform fund upon application approval')
  }
  if (trimmed === 'Initial wallet balance carried into agent account') {
    return t('Initial balance carried into agent account')
  }
  if (trimmed === 'Self-registered on agent subdomain') {
    return t('Self-registered on agent subdomain')
  }
  if (trimmed === 'Async task recalculation profit adjustment') {
    return t('Async task recalculation profit adjustment')
  }
  if (trimmed === 'Initial transfer on child agent creation') {
    return t('Initial transfer on child agent creation')
  }
  if (trimmed === 'Transfer to sub-agent') {
    return t('Transfer to sub-agent')
  }
  if (trimmed === 'Recall from sub-agent') {
    return t('Recall from sub-agent')
  }
  if (trimmed === 'Parent fund') {
    return t('Parent agent fund')
  }
  if (trimmed === 'Parent recall') {
    return t('Parent agent recall')
  }
  const subMatch = SUB_TOPUP_REMARK_RE.exec(trimmed)
  if (subMatch) {
    return t('Customer online top-up ({{provider}})', {
      provider: localizeProviderLabel(subMatch[1], t),
    })
  }
  const agentMatch = AGENT_TOPUP_REMARK_RE.exec(trimmed)
  if (agentMatch) {
    return t('Agent online self-funding ({{provider}})', {
      provider: localizeProviderLabel(agentMatch[1], t),
    })
  }
  const settleMatch = SETTLED_PROFITS_REMARK_RE.exec(trimmed)
  if (settleMatch) {
    return t('Settled {{count}} profit records', {
      count: Number(settleMatch[1]),
    })
  }
  return trimmed
}

export function formatAuditActionLabel(action: string, t: TranslateFn): string {
  const key = AUDIT_ACTION_LABEL_KEYS[action]
  return key ? t(key) : action
}

export function formatAuditActorRole(role: string, t: TranslateFn): string {
  const key = AUDIT_ACTOR_ROLE_LABEL_KEYS[role]
  return key ? t(key) : role
}

function extractReadableTargetName(jsonText?: string): string | null {
  if (!jsonText) return null
  try {
    const parsed = JSON.parse(jsonText) as Record<string, unknown>
    if (!parsed || typeof parsed !== 'object') return null
    for (const field of ['username', 'name', 'desired_name', 'code']) {
      const val = parsed[field]
      if (typeof val === 'string' && val.trim()) {
        return val.trim()
      }
    }
    const nestedAgent = parsed.agent as Record<string, unknown> | undefined
    if (nestedAgent && typeof nestedAgent.name === 'string' && nestedAgent.name.trim()) {
      return nestedAgent.name.trim()
    }
    const nestedApp = parsed.application as Record<string, unknown> | undefined
    if (
      nestedApp &&
      typeof nestedApp.desired_name === 'string' &&
      nestedApp.desired_name.trim()
    ) {
      return nestedApp.desired_name.trim()
    }
  } catch {
    return null
  }
  return null
}

export function formatAuditTargetLabel(
  row: Pick<AgentAuditLog, 'target_type' | 'target_id' | 'after_json' | 'before_json'>,
  t: TranslateFn
): string {
  const typeKey = AUDIT_TARGET_TYPE_LABEL_KEYS[row.target_type]
  const typeLabel = typeKey ? t(typeKey) : row.target_type
  const idPart = row.target_id ? `#${row.target_id}` : ''
  const readableName =
    extractReadableTargetName(row.after_json) ??
    extractReadableTargetName(row.before_json)
  if (readableName && idPart) {
    return `${typeLabel} · ${readableName} (${idPart})`
  }
  if (readableName) {
    return `${typeLabel} · ${readableName}`
  }
  return idPart ? `${typeLabel} ${idPart}` : typeLabel
}

export function formatTemplateDisplayName(
  name: string,
  t: TranslateFn
): string {
  if (name === 'Default') {
    return t('Default Template')
  }
  return name
}

export function formatTemplateDisplayDescription(
  description: string | null | undefined,
  t: TranslateFn
): string {
  const trimmed = (description ?? '').trim()
  if (trimmed === 'Default retail pricing template') {
    return t('Default retail pricing template')
  }
  return trimmed
}
