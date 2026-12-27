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
import { describe, expect, test } from 'vitest'

import {
  buildLedgerCsv,
  escapeCsvCell,
  extractUrlOrigin,
  generateIdempotencyKey,
  isAgentSiteUnavailableError,
  isPlatformFundingHidden,
  normalizeApiUrlForCompare,
  parseQuotaFromInput,
  resolvePreferredAgentApiBaseUrl,
  sanitizeAgentFooterHtml,
  validateHttpsLogoUrl,
  validateSubdomainPrefix,
} from '../lib/helpers'

describe('agent helpers and validation', () => {
  test('generates unique idempotency keys within backend 8-128 char bounds', () => {
    const k1 = generateIdempotencyKey('fund-42')
    const k2 = generateIdempotencyKey('fund-42')
    expect(k1).not.toBe(k2)
    expect(k1.length).toBeGreaterThanOrEqual(8)
    expect(k1.length).toBeLessThanOrEqual(128)
  })

  test('validates subdomain prefixes and blocks reserved names', () => {
    expect(validateSubdomainPrefix('Alice-AI', ['admin', 'new'])).toEqual({
      valid: true,
      normalized: 'alice-ai',
    })
    expect(validateSubdomainPrefix('admin', ['admin']).valid).toBe(false)
    expect(validateSubdomainPrefix('12345').valid).toBe(false)
    expect(validateSubdomainPrefix('ab').valid).toBe(false)
    expect(validateSubdomainPrefix('a--b').valid).toBe(false)
    expect(validateSubdomainPrefix('-abc').valid).toBe(false)
  })

  test('validates HTTPS-only logo URLs', () => {
    expect(validateHttpsLogoUrl('')).toBe(true)
    expect(validateHttpsLogoUrl('https://cdn.28.al/logo.png')).toBe(true)
    expect(validateHttpsLogoUrl('http://cdn.28.al/logo.png')).toBe(false)
    expect(validateHttpsLogoUrl('javascript:alert(1)')).toBe(false)
  })

  test('strictly sanitizes agent footer HTML against XSS, style, and iframe injection', () => {
    const raw =
      '<style>body{display:none}</style><iframe src="https://evil.test"></iframe>' +
      '<img src=x onerror="alert(1)"><script>alert(2)</script>' +
      '<a href="javascript:alert(3)">bad</a>' +
      '<a href="https:">empty-host</a>' +
      '<a href="mailto:">empty-mail</a>' +
      '<a href="//evil.test/x">proto-rel</a>' +
      '<b>bold</b><i>italic</i><small>fine print</small>' +
      '<a href="mailto:help@alice.28.al">Mail</a>' +
      '<a href="https://alice.28.al/help">Support</a> <strong>24/7</strong>'

    const sanitized = sanitizeAgentFooterHtml(raw)
    expect(sanitized).not.toContain('<style')
    expect(sanitized).not.toContain('<iframe')
    expect(sanitized).not.toContain('<script')
    expect(sanitized).not.toContain('<img')
    expect(sanitized).not.toContain('onerror')
    expect(sanitized).not.toContain('javascript:')
    expect(sanitized).not.toContain('<b>')
    expect(sanitized).not.toContain('<i>')
    expect(sanitized).not.toContain('href="https:"')
    expect(sanitized).not.toContain('href="mailto:"')
    expect(sanitized).not.toContain('//evil.test')
    expect(sanitized).toContain('<small>fine print</small>')
    expect(sanitized).toContain('href="mailto:help@alice.28.al"')
    expect(sanitized).toContain('href="https://alice.28.al/help"')
    expect(sanitized).toContain('rel="noopener noreferrer"')
    expect(sanitized).toContain('target="_blank"')
    expect(sanitized).toContain('<strong>24/7</strong>')
  })

  test('detects 404 AGENT_SITE_UNAVAILABLE errors and normalizes API URLs', () => {
    expect(
      isAgentSiteUnavailableError({
        response: { status: 404, data: { code: 'AGENT_SITE_UNAVAILABLE' } },
      })
    ).toBe(true)
    expect(
      isAgentSiteUnavailableError({
        response: { status: 404, data: { code: 'OTHER_ERROR' } },
      })
    ).toBe(false)
    expect(
      isAgentSiteUnavailableError({
        response: { status: 500, data: { code: 'AGENT_SITE_UNAVAILABLE' } },
      })
    ).toBe(false)

    expect(normalizeApiUrlForCompare('https://alice.28.al/v1/')).toBe(
      normalizeApiUrlForCompare('https://alice.28.al')
    )
    expect(extractUrlOrigin('https://alice.28.al/v1')).toBe(
      'https://alice.28.al'
    )
  })

  test('identifies hidden platform funding and preferred agent API base URL', () => {
    expect(isPlatformFundingHidden(undefined)).toBe(false)
    expect(
      isPlatformFundingHidden({ is_agent: false, is_sub_user: false })
    ).toBe(false)
    expect(
      isPlatformFundingHidden({ is_agent: true, is_sub_user: false })
    ).toBe(true)
    expect(
      isPlatformFundingHidden({ is_agent: false, is_sub_user: true })
    ).toBe(true)

    expect(
      resolvePreferredAgentApiBaseUrl({
        is_agent: false,
        is_sub_user: true,
        agent_subdomain_url: 'https://alice.28.al/',
      })
    ).toBe('https://alice.28.al/v1')
  })

  test('converts USD and Quota inputs and escapes CSV formulas safely', () => {
    expect(parseQuotaFromInput('2.5', 'usd', 500000)).toBe(1250000)
    expect(parseQuotaFromInput('1000', 'quota', 500000)).toBe(1000)
    expect(parseQuotaFromInput('1.5', 'quota', 500000)).toBeNull()
    expect(parseQuotaFromInput('-1', 'usd', 500000)).toBeNull()

    expect(escapeCsvCell(-100)).toBe('-100')
    expect(escapeCsvCell('  =CMD()')).toBe("'\u0020\u0020=CMD()")

    const csv = buildLedgerCsv([
      {
        id: 1,
        idempotency_key: 'idem-12345678',
        agent_id: 2,
        sub_user_id: 9,
        type: 'transfer_to_sub',
        amount: 500000,
        agent_quota_before: 1000000,
        agent_quota_after: 500000,
        sub_quota_before: 0,
        sub_quota_after: 500000,
        operator_user_id: 5,
        operator_role: 'agent',
        ref_id: '',
        remark: '=SUM(A1:A2)',
        created_at: 1700000000,
      },
    ])
    expect(csv).toContain("'=SUM(A1:A2)")
    expect(csv).toContain('transfer_to_sub')
    expect(csv).toContain('RelatedAgentID')

    const parentFundCsv = buildLedgerCsv([
      {
        id: 2,
        idempotency_key: 'peer:12345678',
        agent_id: 2,
        related_agent_id: 1,
        sub_user_id: 0,
        type: 'parent_fund',
        amount: 500000,
        agent_quota_before: 0,
        agent_quota_after: 500000,
        sub_quota_before: 0,
        sub_quota_after: 0,
        operator_user_id: 10,
        operator_role: 'agent',
        ref_id: 'parent_agent:1',
        remark: 'Parent fund',
        created_at: 1700000000,
      },
    ])
    const dataCols = parentFundCsv.split('\n')[1]?.split(',') ?? []
    expect(dataCols[3]).toBe('1') // RelatedAgentID
    expect(dataCols[7]).toBe('') // SubQuotaBefore masked
    expect(dataCols[8]).toBe('') // SubQuotaAfter masked
  })
})
