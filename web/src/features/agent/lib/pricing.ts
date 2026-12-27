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
import type { AgentPriceRuleType, AgentPricingSnapshot } from '../types'

export const MAX_AGENT_RULE_RATIO = 100
export const MAX_AGENT_RULE_FIXED_PRICE = 1000
export const MIN_DEFAULT_MARKUP_RATIO = 1

export type RetailRuleMode = 'default' | AgentPriceRuleType

export interface RetailRuleEvaluation {
  valid: boolean
  isInverted: boolean
  wholesaleEffRatio: number
  retailEffRatio: number | null
  marginRatio: number | null
  marginPercent: number | null
  errorKey?: string
}

const STRICT_POSITIVE_DECIMAL_REGEX = /^\d+(?:\.\d+)?$/

export function parsePositiveDecimal(raw: string | number): number | null {
  const str = String(raw).trim()
  if (!str || !STRICT_POSITIVE_DECIMAL_REGEX.test(str)) return null
  const num = Number(str)
  if (!Number.isFinite(num) || num <= 0) return null
  return num
}

export function validatePriceRuleInput(params: {
  ruleType: AgentPriceRuleType
  ruleValue: string
  supportsFixedPrice: boolean
}): { valid: boolean; value: number | null; errorKey?: string } {
  const num = parsePositiveDecimal(params.ruleValue)
  if (num === null) {
    return {
      valid: false,
      value: null,
      errorKey: 'Price value must be a positive number',
    }
  }

  if (params.ruleType === 'fixed_price') {
    if (!params.supportsFixedPrice) {
      return {
        valid: false,
        value: null,
        errorKey:
          'Fixed price rule is only supported for single fixed-price models',
      }
    }
    if (num > MAX_AGENT_RULE_FIXED_PRICE) {
      return {
        valid: false,
        value: null,
        errorKey: 'Fixed price cannot exceed 1000 USD',
      }
    }
    return { valid: true, value: num }
  }

  if (num > MAX_AGENT_RULE_RATIO) {
    return {
      valid: false,
      value: null,
      errorKey: 'Ratio cannot exceed 100',
    }
  }
  return { valid: true, value: num }
}

/**
 * Evaluate a single model row in an agent retail pricing template.
 * Computes the effective retail ratio, gross margin percentage, and checks
 * the strict anti-inversion invariant: retailEff >= wholesaleEff.
 */
export function evaluateRetailRule(params: {
  mode: RetailRuleMode
  ruleValue: string
  platformModelPrice: number
  supportsFixedPrice: boolean
  wholesaleEffRatio: string | number
  defaultMarkupRatio: string | number
}): RetailRuleEvaluation {
  const wholesaleEff = parsePositiveDecimal(params.wholesaleEffRatio) ?? 1
  const defaultMarkup = parsePositiveDecimal(params.defaultMarkupRatio) ?? 1

  if (params.mode === 'default') {
    const retailEff = wholesaleEff * defaultMarkup
    const isInverted = retailEff < wholesaleEff
    const marginRatio = retailEff - wholesaleEff
    const marginPercent = retailEff > 0 ? (marginRatio / retailEff) * 100 : 0
    return {
      valid: !isInverted,
      isInverted,
      wholesaleEffRatio: wholesaleEff,
      retailEffRatio: retailEff,
      marginRatio,
      marginPercent,
      errorKey: isInverted
        ? 'Retail price cannot be lower than wholesale price'
        : undefined,
    }
  }

  const checked = validatePriceRuleInput({
    ruleType: params.mode,
    ruleValue: params.ruleValue,
    supportsFixedPrice: params.supportsFixedPrice,
  })
  if (!checked.valid || checked.value === null) {
    return {
      valid: false,
      isInverted: false,
      wholesaleEffRatio: wholesaleEff,
      retailEffRatio: null,
      marginRatio: null,
      marginPercent: null,
      errorKey: checked.errorKey,
    }
  }

  let retailEff: number
  if (params.mode === 'fixed_price') {
    if (params.platformModelPrice <= 0) {
      return {
        valid: false,
        isInverted: false,
        wholesaleEffRatio: wholesaleEff,
        retailEffRatio: null,
        marginRatio: null,
        marginPercent: null,
        errorKey:
          'Fixed price rule is only supported for single fixed-price models',
      }
    }
    retailEff = checked.value / params.platformModelPrice
  } else {
    retailEff = checked.value
  }

  // Match backend exact decimal anti-inversion rule (strictly >= wholesaleEff)
  const isInverted = retailEff < wholesaleEff
  const marginRatio = retailEff - wholesaleEff
  const marginPercent = retailEff > 0 ? (marginRatio / retailEff) * 100 : 0

  return {
    valid: !isInverted,
    isInverted,
    wholesaleEffRatio: wholesaleEff,
    retailEffRatio: retailEff,
    marginRatio,
    marginPercent,
    errorKey: isInverted
      ? 'Retail price cannot be lower than wholesale price'
      : undefined,
  }
}

export function parsePricingSnapshot(
  raw?: string | null
): AgentPricingSnapshot | null {
  if (!raw || !raw.trim()) return null
  try {
    const parsed = JSON.parse(raw) as unknown
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as AgentPricingSnapshot
    }
    return null
  } catch {
    return null
  }
}

export function formatRatioNumber(
  value: string | number | null | undefined,
  digits = 4
): string {
  if (value == null || value === '') return '-'
  const num = Number(value)
  if (!Number.isFinite(num)) return String(value)
  return num.toFixed(digits).replace(/(\.\d*?[1-9])0+$/, '$1').replace(/\.0+$/, '')
}

/**
 * Round a suggested fixed price UP at 6 decimal places so that dividing by
 * `platformModelPrice` never undercuts `wholesaleEff` on backend exact decimal check.
 */
export function roundUpFixedPrice(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return '0'
  const roundedUp = Math.ceil(value * 1e6 - 1e-12) / 1e6
  return formatRatioNumber(roundedUp, 6)
}
