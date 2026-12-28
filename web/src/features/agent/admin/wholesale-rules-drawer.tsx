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

import {
  getAdminWholesaleRules,
  listPlatformPricingModels,
  updateAdminWholesaleRules,
} from '../api'
import { AGENT_QUERY_KEYS } from '../constants'
import { shouldRetryAgentReadQuery } from '../lib/helpers'
import { parsePositiveDecimal, validatePriceRuleInput } from '../lib/pricing'
import type {
  AdminAgentSummary,
  AgentPriceInversionWarning,
  AgentPriceRuleType,
} from '../types'

interface EditableRuleRow {
  model_name: string
  rule_type: AgentPriceRuleType
  rule_value: string
  enabled: boolean
}

interface WholesaleRulesDrawerProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  agent: AdminAgentSummary | null
  canEdit: boolean
}

export function WholesaleRulesDrawer(props: WholesaleRulesDrawerProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const agentId = props.agent?.id ?? 0

  const [draftRatio, setDraftRatio] = useState<string | null>(null)
  const [draftRows, setDraftRows] = useState<EditableRuleRow[] | null>(null)
  const [newModelName, setNewModelName] = useState('')
  const [warnings, setWarnings] = useState<AgentPriceInversionWarning[]>([])

  const rulesQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.adminWholesaleRules(agentId),
    queryFn: () => getAdminWholesaleRules(agentId),
    enabled: props.open && agentId > 0,
    retry: shouldRetryAgentReadQuery,
  })

  const { data: platformModels = [] } = useQuery({
    queryKey: AGENT_QUERY_KEYS.platformPricingModels,
    queryFn: listPlatformPricingModels,
    enabled: props.open,
    staleTime: 5 * 60 * 1000,
    retry: shouldRetryAgentReadQuery,
  })

  const modelMetaMap = useMemo(() => {
    const map = new Map<
      string,
      { supportsFixedPrice: boolean; modelPrice: number }
    >()
    for (const m of platformModels) {
      map.set(m.model_name, {
        supportsFixedPrice:
          m.billing_mode !== 'tiered_expr' &&
          m.quota_type === 1 &&
          m.model_price > 0,
        modelPrice: m.model_price,
      })
    }
    return map
  }, [platformModels])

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
      setNewModelName('')
    }
    props.onOpenChange(open)
  }

  const addRow = () => {
    const trimmed = newModelName.trim()
    if (!trimmed) return
    if (rows.some((r) => r.model_name === trimmed)) {
      toast.error(t('A rule for this model already exists'))
      return
    }
    updateRows((prev) => [
      ...prev,
      {
        model_name: trimmed,
        rule_type: 'ratio',
        rule_value: defaultRatio || '1.0',
        enabled: true,
      },
    ])
    setNewModelName('')
  }

  const ruleTypeItems = useMemo<Record<string, string>>(
    () => ({
      ratio: t('Ratio'),
      fixed_price: t('Fixed Price (USD)'),
    }),
    [t]
  )

  const saveMutation = useMutation({
    mutationFn: async () => {
      const parsedDefault = parsePositiveDecimal(defaultRatio)
      if (
        parsedDefault === null ||
        parsedDefault < 0.000001 ||
        parsedDefault > 100
      ) {
        throw new Error(t('Wholesale ratio must be between 0.000001 and 100'))
      }
      for (const row of rows) {
        const meta = modelMetaMap.get(row.model_name)
        const check = validatePriceRuleInput({
          ruleType: row.rule_type,
          ruleValue: row.rule_value,
          supportsFixedPrice: meta ? meta.supportsFixedPrice : true,
        })
        if (!check.valid) {
          throw new Error(
            `${row.model_name}: ${t(check.errorKey ?? 'Invalid price rule')}`
          )
        }
      }
      return updateAdminWholesaleRules(agentId, {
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
      setDraftRatio(null)
      setDraftRows(null)
      toast.success(t('Wholesale rules saved'))
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.adminWholesaleRules(agentId),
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
          <SheetTitle>{t('Wholesale Price Rules')}</SheetTitle>
          <SheetDescription>
            {props.agent ? `${props.agent.name} (${props.agent.code})` : ''}
          </SheetDescription>
        </SheetHeader>

        <div className='min-h-0 flex-1 space-y-4 overflow-y-auto px-4 pb-4'>
          <Alert>
            <Info className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Pricing Stacking Rule')}</AlertTitle>
            <AlertDescription>
              {t(
                'Wholesale ratios stack on top of the upstream group ratio (group_ratio). Fixed price rules apply only to single fixed-price models.'
              )}
            </AlertDescription>
          </Alert>

          {warnings.length > 0 && (
            <Alert variant='destructive'>
              <AlertTriangle className='size-4' aria-hidden='true' />
              <AlertTitle>
                {t('Retail Price Inversion Warning ({{count}})', {
                  count: warnings.length,
                })}
              </AlertTitle>
              <AlertDescription className='space-y-1'>
                <p>
                  {t(
                    'The following agent retail rules are now below wholesale cost and will be floored at runtime (zero profit) until updated:'
                  )}
                </p>
                <ul className='list-disc pl-4 text-xs'>
                  {warnings.map((w) => (
                    <li
                      key={`${w.child_agent_id ?? 0}-${w.template_id ?? 0}-${w.model_name}-${w.wholesale_eff}-${w.retail_eff}`}
                    >
                      {w.child_agent_name ? `${w.child_agent_name} · ` : ''}
                      {w.template_name ? `${w.template_name} · ` : ''}
                      {w.model_name} ({t('Wholesale')} {w.wholesale_eff} &gt;{' '}
                      {t('Retail')} {w.retail_eff})
                    </li>
                  ))}
                </ul>
              </AlertDescription>
            </Alert>
          )}

          {rulesQuery.isLoading && <LoadingState />}
          {!rulesQuery.isLoading && rulesQuery.isError && (
            <ErrorState onRetry={() => void rulesQuery.refetch()} />
          )}
          {!rulesQuery.isLoading && !rulesQuery.isError && (
            <>
              <div className='space-y-1.5 rounded-lg border p-3'>
                <Label htmlFor='wholesale-default-ratio'>
                  {t('Default Wholesale Ratio')}
                </Label>
                <Input
                  id='wholesale-default-ratio'
                  type='number'
                  step='0.01'
                  min='0.000001'
                  max='100'
                  disabled={!props.canEdit}
                  value={defaultRatio}
                  onChange={(e) => setDraftRatio(e.target.value)}
                />
              </div>

              {props.canEdit && (
                <div className='flex gap-2'>
                  <Input
                    list='platform-wholesale-models'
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
                  <datalist id='platform-wholesale-models'>
                    {platformModels.map((m) => (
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
                    const meta = modelMetaMap.get(row.model_name)
                    const fixedUnsupported =
                      meta !== undefined && !meta.supportsFixedPrice
                    return (
                      <div
                        key={row.model_name}
                        className='grid items-center gap-2 rounded-lg border p-3 sm:grid-cols-[minmax(0,1.4fr)_130px_110px_auto_auto]'
                      >
                        <div className='min-w-0'>
                          <div className='truncate font-mono text-xs font-medium'>
                            {row.model_name}
                          </div>
                          {meta && meta.modelPrice > 0 && (
                            <div className='text-muted-foreground text-xs'>
                              {t('Base')}: ${meta.modelPrice}
                            </div>
                          )}
                        </div>
                        <Select
                          disabled={!props.canEdit}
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
                          disabled={!props.canEdit}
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
                          disabled={!props.canEdit}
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
                        {props.canEdit && (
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
            onClick={() => props.onOpenChange(false)}
          >
            {t('Close')}
          </Button>
          {props.canEdit && (
            <Button
              type='button'
              onClick={() => saveMutation.mutate()}
              disabled={
                saveMutation.isPending ||
                rulesQuery.isLoading ||
                rulesQuery.isError ||
                !rulesQuery.data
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
