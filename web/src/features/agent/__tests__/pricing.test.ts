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
  evaluateRetailRule,
  formatRatioNumber,
  parsePricingSnapshot,
  roundUpFixedPrice,
  validatePriceRuleInput,
} from '../lib/pricing'

describe('agent retail pricing and anti-inversion evaluation', () => {
  test('computes retail ratio and gross margin under default markup mode', () => {
    const result = evaluateRetailRule({
      mode: 'default',
      ruleValue: '',
      platformModelPrice: 0,
      supportsFixedPrice: false,
      wholesaleEffRatio: '0.800000',
      defaultMarkupRatio: '1.250000',
    })

    expect(result.valid).toBe(true)
    expect(result.isInverted).toBe(false)
    expect(result.retailEffRatio).toBeCloseTo(1.0, 6)
    expect(result.marginPercent).toBeCloseTo(20, 6)
  })

  test('flags price inversion when custom ratio is below wholesale ratio', () => {
    const result = evaluateRetailRule({
      mode: 'ratio',
      ruleValue: '0.75',
      platformModelPrice: 0,
      supportsFixedPrice: false,
      wholesaleEffRatio: '0.800000',
      defaultMarkupRatio: '1.200000',
    })

    expect(result.valid).toBe(false)
    expect(result.isInverted).toBe(true)
    expect(result.errorKey).toBe(
      'Retail price cannot be lower than wholesale price'
    )
  })

  test('allows fixed_price above wholesale cost for single fixed-price models', () => {
    const result = evaluateRetailRule({
      mode: 'fixed_price',
      ruleValue: '0.06',
      platformModelPrice: 0.05,
      supportsFixedPrice: true,
      wholesaleEffRatio: '0.800000',
      defaultMarkupRatio: '1.200000',
    })

    expect(result.valid).toBe(true)
    expect(result.isInverted).toBe(false)
    expect(result.retailEffRatio).toBeCloseTo(1.2, 6)
    expect(result.marginPercent).toBeCloseTo((0.4 / 1.2) * 100, 4)
  })

  test('rejects fixed_price below wholesale equivalent price', () => {
    const result = evaluateRetailRule({
      mode: 'fixed_price',
      ruleValue: '0.03',
      platformModelPrice: 0.05,
      supportsFixedPrice: true,
      wholesaleEffRatio: '0.800000',
      defaultMarkupRatio: '1.200000',
    })

    expect(result.valid).toBe(false)
    expect(result.isInverted).toBe(true)
  })

  test('rejects fixed_price mode on token or tiered models', () => {
    const result = evaluateRetailRule({
      mode: 'fixed_price',
      ruleValue: '0.10',
      platformModelPrice: 0.05,
      supportsFixedPrice: false,
      wholesaleEffRatio: '1.000000',
      defaultMarkupRatio: '1.200000',
    })

    expect(result.valid).toBe(false)
    expect(result.isInverted).toBe(false)
    expect(result.errorKey).toBe(
      'Fixed price rule is only supported for single fixed-price models'
    )
  })

  test('enforces upper bounds for ratio and fixed_price inputs', () => {
    expect(
      validatePriceRuleInput({
        ruleType: 'ratio',
        ruleValue: '100.1',
        supportsFixedPrice: false,
      }).valid
    ).toBe(false)

    expect(
      validatePriceRuleInput({
        ruleType: 'fixed_price',
        ruleValue: '1000.01',
        supportsFixedPrice: true,
      }).valid
    ).toBe(false)

    expect(
      validatePriceRuleInput({
        ruleType: 'ratio',
        ruleValue: '0',
        supportsFixedPrice: false,
      }).valid
    ).toBe(false)
  })

  test('strictly rejects retail ratio even 1e-10 below wholesale and rounds fixed price up', () => {
    const slightlyBelow = evaluateRetailRule({
      mode: 'ratio',
      ruleValue: '0.7999999999',
      platformModelPrice: 0,
      supportsFixedPrice: false,
      wholesaleEffRatio: '0.800000',
      defaultMarkupRatio: '1.200000',
    })
    expect(slightlyBelow.valid).toBe(false)
    expect(slightlyBelow.isInverted).toBe(true)

    const suggested = roundUpFixedPrice(0.03 * 0.777777)
    expect(Number(suggested)).toBeGreaterThanOrEqual(0.03 * 0.777777)
    const evaluated = evaluateRetailRule({
      mode: 'fixed_price',
      ruleValue: suggested,
      platformModelPrice: 0.03,
      supportsFixedPrice: true,
      wholesaleEffRatio: '0.777777',
      defaultMarkupRatio: '1.000000',
    })
    expect(evaluated.valid).toBe(true)
    expect(evaluated.isInverted).toBe(false)
  })

  test('parses pricing snapshot JSON safely and handles malformed input', () => {
    expect(
      parsePricingSnapshot(
        JSON.stringify({
          upstream_group_ratio: '1.5',
          floor_applied: true,
        })
      )
    ).toEqual({
      upstream_group_ratio: '1.5',
      floor_applied: true,
    })

    expect(parsePricingSnapshot('not-json')).toBeNull()
    expect(parsePricingSnapshot('')).toBeNull()
    expect(formatRatioNumber('1.200000')).toBe('1.2')
  })
})
