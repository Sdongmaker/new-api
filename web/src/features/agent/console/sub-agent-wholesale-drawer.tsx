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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Info, Plus, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'
import { cn } from '@/lib/utils'

import {
  getAgentPricingCatalog,
  getSubAgentWholesaleRules,
  updateSubAgentWholesaleRules,
} from '../api'
import { AGENT_QUERY_KEYS } from '../constants'
import { shouldRetryAgentReadQuery } from '../lib/helpers'
import {
  formatRatioNumber,
  parsePositiveDecimal,
  validatePriceRuleInput,
} from '../lib/pricing'
import type {
  AgentPriceInversionWarning,
  AgentPriceRuleType,
  SubAgentRow,
} from '../types'

interface EditableRuleRow {
  model_name: string
  rule_type: AgentPriceRuleType
  rule_value: string
  enabled: boolean
}

interface SubAgentWholesaleDrawerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  subAgent: SubAgentRow | null
  readOnly: boolean
}

export function SubAgentWholesaleDrawer(props: SubAgentWholesaleDrawerProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const subAgentId = props.subAgent?.id ?? 0

  const [draftRatio, setDraftRatio] = useState<string | null>(null)
  const [draftRows, setDraftRows] = useState<EditableRuleRow[] | null>(null)
  const [newModelName, setNewModelName] = useState('')
  const [warnings, setWarnings] = useState<AgentPriceInversionWarning[]>([])
  const [hasDownstreamInversions, setHasDownstreamInversions] = useState(false)

  const rulesQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.subAgentWholesaleRules(subAgentId),
    queryFn: () => getSubAgentWholesaleRules(subAgentId),
    enabled: props.open && subAgentId > 0,
    retry: shouldRetryAgentReadQuery,
  })

  const catalogQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingCatalog,
    queryFn: getAgentPricingCatalog,
    enabled: props.open,
    staleTime: 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })
  const catalog = catalogQuery.data
  const queriesLoading = rulesQuery.isLoading || catalogQuery.isLoading
  const queriesError = rulesQuery.isError || catalogQuery.isError

  const parentCatalogMap = useMemo(() => {
    const map = new Map<
      string,
      {
        supportsFixedPrice: boolean
        platformModelPrice: number
        parentWholesaleEff: number
      }
    >()
    for (const item of catalog?.items ?? []) {
      map.set(item.model_name, {
        supportsFixedPrice: item.supports_fixed_price,
        platformModelPrice: item.platform_model_price,
        parentWholesaleEff: parsePositiveDecimal(item.wholesale_eff_ratio) ?? 1,
      })
    }
    return map
  }, [catalog])

  const parentDefaultWholesale =
    parsePositiveDecimal(
      rulesQuery.data?.parent_wholesale_ratio ??
        catalog?.effective_default_wholesale_ratio ??
        catalog?.default_wholesale_ratio ??
        '1'
    ) ?? 1

  const defaultRatio =
    draftRatio ?? rulesQuery.data?.default_wholesale_ratio ?? '1.000000'

  const baseRows = useMemo<EditableRuleRow[]>(
    () =>
      (rulesQuery.data?.rules ?? []).map((r) => ({
        model_name: r.model_name,
        rule_type: r.rule_type,
        rule_value: r.rule_value,
        enabled: r.enabled !== 0,
      })),
    [rulesQuery.data?.rules]
  )

  const rows = draftRows ?? baseRows

  const updateRows = (
    updater: (prev: EditableRuleRow[]) => EditableRuleRow[]
  ) => {
    setDraftRows((prev) => updater(prev ?? baseRows))
  }

  const handleOpenChange = (open: boolean) => {
    if (!open) {
      setDraftRatio(null)
      setDraftRows(null)
      setWarnings([])
      setHasDownstreamInversions(false)
      setNewModelName('')
    }
    props.onOpenChange(open)
  }

  const ruleTypeItems = useMemo<Record<string, string>>(
    () => ({
      ratio: t('Ratio'),
      fixed_price: t('Fixed Price (USD)'),
    }),
    [t]
  )

  const parsedDefaultRatio = parsePositiveDecimal(defaultRatio)
  const defaultRatioError = useMemo(() => {
    if (
      parsedDefaultRatio === null ||
      parsedDefaultRatio < 0.000001 ||
      parsedDefaultRatio > 100
    ) {
      return t('Wholesale ratio must be between 0.000001 and 100')
    }
    if (parsedDefaultRatio < parentDefaultWholesale) {
      return t('Child wholesale ratio cannot be lower than parent wholesale ratio')
    }
    return null
  }, [parentDefaultWholesale, parsedDefaultRatio, t])

  const rowEvaluations = useMemo(() => {
    return rows.map((row) => {
      const meta = parentCatalogMap.get(row.model_name)
      const parentFloor = meta?.parentWholesaleEff ?? parentDefaultWholesale
      const check = validatePriceRuleInput({
        ruleType: row.rule_type,
        ruleValue: row.rule_value,
        supportsFixedPrice: meta ? meta.supportsFixedPrice : true,
      })
      if (!check.valid || check.value === null) {
        return {
          valid: false,
          error: t(check.errorKey ?? 'Invalid price rule'),
          parentFloor,
        }
      }
      let childEff = check.value
      if (row.rule_type === 'fixed_price') {
        if (!meta || meta.platformModelPrice <= 0) {
          return {
            valid: false,
            error: t(
              'Fixed price rule is only supported for single fixed-price models'
            ),
            parentFloor,
          }
        }
        childEff = check.value / meta.platformModelPrice
      }
      if (row.enabled && childEff < parentFloor) {
        return {
          valid: false,
          error: t(
            'Child wholesale price cannot be lower than parent wholesale price'
          ),
          parentFloor,
        }
      }
      return { valid: true, error: null, parentFloor }
    })
  }, [parentCatalogMap, parentDefaultWholesale, rows, t])

  const hasValidationErrors =
    Boolean(defaultRatioError) || rowEvaluations.some((ev) => !ev.valid)

  const addRow = () => {
    const trimmed = newModelName.trim()
    if (!trimmed) return
    if (rows.some((r) => r.model_name === trimmed)) {
      toast.error(t('A rule for this model already exists'))
      return
    }
    const meta = parentCatalogMap.get(trimmed)
    const suggested = Math.max(
      parsedDefaultRatio ?? parentDefaultWholesale,
      meta?.parentWholesaleEff ?? parentDefaultWholesale
    )
    updateRows((prev) => [
      ...prev,
      {
        model_name: trimmed,
        rule_type: 'ratio',
        rule_value: formatRatioNumber(suggested, 4),
        enabled: true,
      },
    ])
    setNewModelName('')
  }

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (defaultRatioError) {
        throw new Error(defaultRatioError)
      }
      for (let i = 0; i < rows.length; i++) {
        const ev = rowEvaluations[i]
        if (ev && !ev.valid) {
          throw new Error(`${rows[i].model_name}: ${ev.error}`)
        }
      }
      return updateSubAgentWholesaleRules(subAgentId, {
        default_wholesale_ratio: defaultRatio.trim(),
        rules: rows.map((r) => ({
          model_name: r.model_name,
          rule_type: r.rule_type,
          rule_value: r.rule_value.trim(),
          enabled: r.enabled ? 1 : 0,
        })),
      })
    },
    meta: { errorToast: false },
    onSuccess: (res) => {
      setWarnings(res.inversion_warnings)
      setHasDownstreamInversions(Boolean(res.has_downstream_inversions))
      setDraftRatio(null)
      setDraftRows(null)
      toast.success(t('Sub-agent wholesale rules saved'))
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.subAgentWholesaleRules(subAgentId),
      })
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to save wholesale rules'))
    },
  })

  return (
    <Sheet open={props.open} onOpenChange={handleOpenChange}>
      <SheetContent side='right' className='w-full sm:max-w-2xl'>
        <SheetHeader>
          <SheetTitle>{t('Sub-Agent Wholesale Rules')}</SheetTitle>
          <SheetDescription>
            {props.subAgent
              ? `${props.subAgent.name} (${props.subAgent.code})`
              : ''}
          </SheetDescription>
        </SheetHeader>

        <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-4 pb-4'>
          <Alert>
            <Info className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Anti-Inversion Floor Rule')}</AlertTitle>
            <AlertDescription>
              {t(
                'Child wholesale prices must be greater than or equal to your own effective wholesale cost ({{ratio}}x default).',
                { ratio: formatRatioNumber(parentDefaultWholesale) }
              )}
            </AlertDescription>
          </Alert>

          {(warnings.length > 0 || hasDownstreamInversions) && (
            <Alert variant='destructive'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>
                {warnings.length > 0
                  ? t('Downstream Cost-Floor Warning ({{count}})', {
                      count: warnings.length,
                    })
                  : t('Downstream Cost-Floor Warning')}
              </AlertTitle>
              <AlertDescription className='space-y-1'>
                {warnings.length > 0 ? (
                  <>
                    <p>
                      {t(
                        'The following downstream pricing rules are now below this wholesale cost and will be floored at runtime (0% margin):'
                      )}
                    </p>
                    <ul className='list-disc pl-4 text-xs'>
                      {warnings.map((w) => (
                        <li
                          key={`${w.template_id ?? 0}-${w.model_name}-${w.wholesale_eff}-${w.retail_eff}`}
                        >
                          {w.template_name ? `${w.template_name} · ` : ''}
                          {w.model_name} ({t('Wholesale')} {w.wholesale_eff}{' '}
                          &gt; {t('Retail')} {w.retail_eff})
                        </li>
                      ))}
                    </ul>
                  </>
                ) : (
                  <p>
                    {t(
                      'One or more downstream pricing rules hit the cost floor (0% margin) due to the wholesale increase.'
                    )}
                  </p>
                )}
              </AlertDescription>
            </Alert>
          )}

          {queriesLoading && <LoadingState />}
          {!queriesLoading && queriesError && (
            <ErrorState
              onRetry={() => {
                void rulesQuery.refetch()
                void catalogQuery.refetch()
              }}
            />
          )}
          {!queriesLoading && !queriesError && (
            <>
              <div className='space-y-1.5 rounded-lg border p-3'>
                <div className='flex items-center justify-between gap-2'>
                  <Label htmlFor='sub-agent-wholesale-default'>
                    {t('Default Wholesale Ratio')}
                  </Label>
                  <span className='text-muted-foreground font-mono text-xs'>
                    {t('Your floor')}: {formatRatioNumber(parentDefaultWholesale)}x
                  </span>
                </div>
                <Input
                  id='sub-agent-wholesale-default'
                  type='number'
                  step='0.01'
                  min={String(parentDefaultWholesale)}
                  max='100'
                  disabled={props.readOnly}
                  aria-invalid={Boolean(defaultRatioError)}
                  className={cn(
                    defaultRatioError &&
                      'border-destructive focus-visible:border-destructive'
                  )}
                  value={defaultRatio}
                  onChange={(e) => setDraftRatio(e.target.value)}
                />
                {defaultRatioError && (
                  <p className='text-destructive text-xs'>{defaultRatioError}</p>
                )}
              </div>

              {!props.readOnly && (
                <div className='flex gap-2'>
                  <Input
                    list='parent-catalog-wholesale-models'
                    value={newModelName}
                    onChange={(e) => setNewModelName(e.target.value)}
                    placeholder={t('Add model override (e.g. gpt-4o)...')}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault()
                        addRow()
                      }
                    }}
                  />
                  <datalist id='parent-catalog-wholesale-models'>
                    {(catalog?.items ?? []).map((m) => (
                      <option key={m.model_name} value={m.model_name} />
                    ))}
                  </datalist>
                  <Button type='button' variant='outline' onClick={addRow}>
                    <Plus className='size-4' aria-hidden='true' />
                    {t('Add')}
                  </Button>
                </div>
              )}

              {rows.length === 0 ? (
                <EmptyState
                  bordered
                  className='min-h-[160px]'
                  title={t('No model-specific wholesale rules')}
                  description={t(
                    'All allowed models currently inherit the default wholesale ratio.'
                  )}
                />
              ) : (
                <div className='space-y-2'>
                  {rows.map((row, idx) => {
                    const meta = parentCatalogMap.get(row.model_name)
                    const fixedUnsupported =
                      meta !== undefined && !meta.supportsFixedPrice
                    const ev = rowEvaluations[idx]
                    return (
                      <div
                        key={row.model_name}
                        className={cn(
                          'space-y-1.5 rounded-lg border p-3',
                          ev && !ev.valid && 'border-destructive/50 bg-destructive/5'
                        )}
                      >
                        <div className='grid items-center gap-2 sm:grid-cols-[minmax(0,1.4fr)_130px_110px_auto_auto]'>
                          <div className='min-w-0'>
                            <div className='truncate font-mono text-xs font-medium'>
                              {row.model_name}
                            </div>
                            <div className='text-muted-foreground font-mono text-[11px]'>
                              {t('Your floor')}:{' '}
                              {formatRatioNumber(ev?.parentFloor ?? parentDefaultWholesale)}x
                            </div>
                          </div>
                          <Select
                            disabled={props.readOnly}
                            value={row.rule_type}
                            items={ruleTypeItems}
                            onValueChange={(v) => {
                              if (!v) return
                              updateRows((prev) =>
                                prev.map((item, i) =>
                                  i === idx
                                    ? {
                                        ...item,
                                        rule_type: v as AgentPriceRuleType,
                                      }
                                    : item
                                )
                              )
                            }}
                          >
                            <SelectTrigger className='w-full'>
                              <SelectValue>
                                {ruleTypeItems[row.rule_type] ?? t('Ratio')}
                              </SelectValue>
                            </SelectTrigger>
                            <SelectContent>
                              <SelectItem value='ratio'>{t('Ratio')}</SelectItem>
                              <SelectItem
                                value='fixed_price'
                                disabled={fixedUnsupported}
                              >
                                {t('Fixed Price (USD)')}
                              </SelectItem>
                            </SelectContent>
                          </Select>
                          <Input
                            type='number'
                            step='0.0001'
                            min='0'
                            disabled={props.readOnly}
                            aria-invalid={Boolean(ev && !ev.valid)}
                            value={row.rule_value}
                            onChange={(e) => {
                              const val = e.target.value
                              updateRows((prev) =>
                                prev.map((item, i) =>
                                  i === idx ? { ...item, rule_value: val } : item
                                )
                              )
                            }}
                          />
                          <Switch
                            disabled={props.readOnly}
                            checked={row.enabled}
                            onCheckedChange={(checked) => {
                              updateRows((prev) =>
                                prev.map((item, i) =>
                                  i === idx ? { ...item, enabled: checked } : item
                                )
                              )
                            }}
                            aria-label={t('Enabled')}
                          />
                          {!props.readOnly && (
                            <Button
                              type='button'
                              size='icon'
                              variant='ghost'
                              aria-label={t('Remove')}
                              onClick={() =>
                                updateRows((prev) =>
                                  prev.filter((_, i) => i !== idx)
                                )
                              }
                            >
                              <Trash2 className='size-4' />
                            </Button>
                          )}
                        </div>
                        {ev && !ev.valid && ev.error && (
                          <p className='text-destructive text-xs'>{ev.error}</p>
                        )}
                      </div>
                    )
                  })}
                </div>
              )}
            </>
          )}
        </div>

        <SheetFooter className='border-t sm:flex-row sm:justify-end'>
          <Button
            type='button'
            variant='outline'
            onClick={() => handleOpenChange(false)}
          >
            {t('Close')}
          </Button>
          {!props.readOnly && (
            <Button
              type='button'
              onClick={() => saveMutation.mutate()}
              disabled={
                saveMutation.isPending ||
                hasValidationErrors ||
                queriesLoading ||
                queriesError ||
                !rulesQuery.data ||
                !catalog
              }
            >
              {saveMutation.isPending
                ? t('Saving...')
                : t('Save Wholesale Rules')}
            </Button>
          )}
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
