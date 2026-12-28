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
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import {
  AlertTriangle,
  Edit3,
  Info,
  Plus,
  Save,
  Search,
  Star,
  Trash2,
  Users,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { useDebounce } from '@/hooks/use-debounce'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  batchBindAgentPricingTemplate,
  createAgentPricingTemplate,
  deleteAgentPricingTemplate,
  getAgentPricingCatalog,
  getAgentPricingTemplateRules,
  listAgentPricingTemplates,
  listAgentSubUsers,
  updateAgentPricingTemplate,
  updateAgentPricingTemplateRules,
} from '../api'
import { ServerPagination } from '../components/server-pagination'
import { AGENT_QUERY_KEYS } from '../constants'
import {
  formatTemplateDisplayDescription,
  formatTemplateDisplayName,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import {
  evaluateRetailRule,
  formatRatioNumber,
  MIN_DEFAULT_MARKUP_RATIO,
  parsePositiveDecimal,
  roundUpFixedPrice,
  type RetailRuleMode,
} from '../lib/pricing'
import type {
  AgentPriceRuleInput,
  AgentPricingTemplateItem,
} from '../types'

interface DraftModelRule {
  mode: RetailRuleMode
  value: string
}

interface AgentPricingTabProps {
  readOnly: boolean
}

export function AgentPricingTab(props: AgentPricingTabProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000

  const ruleModeItems = useMemo<Record<string, string>>(
    () => ({
      default: t('Default Markup'),
      ratio: t('Custom Ratio'),
      fixed_price: t('Fixed Price (USD)'),
    }),
    [t]
  )

  const [selectedTemplateId, setSelectedTemplateId] = useState<number>(0)
  const [modelSearch, setModelSearch] = useState('')
  const [draftOverrides, setDraftOverrides] = useState<{
    templateId: number
    rules: Record<string, DraftModelRule>
  } | null>(null)

  const [tplDialogOpen, setTplDialogOpen] = useState(false)
  const [editingTpl, setEditingTpl] =
    useState<AgentPricingTemplateItem | null>(null)
  const [tplName, setTplName] = useState('')
  const [tplDesc, setTplDesc] = useState('')
  const [tplMarkup, setTplMarkup] = useState('1.2')
  const [tplDefault, setTplDefault] = useState(false)

  const [deletingTpl, setDeletingTpl] =
    useState<AgentPricingTemplateItem | null>(null)
  const [bindingTpl, setBindingTpl] =
    useState<AgentPricingTemplateItem | null>(null)
  const [selectedSubUserIds, setSelectedSubUserIds] = useState<number[]>([])
  const [bindKeyword, setBindKeyword] = useState('')
  const [bindPage, setBindPage] = useState(1)
  const [bindPageSize, setBindPageSize] = useState(20)
  const debouncedBindKeyword = useDebounce(bindKeyword, 300)

  const templatesQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingTemplates,
    queryFn: listAgentPricingTemplates,
    retry: shouldRetryAgentReadQuery,
  })

  const catalogQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingCatalog,
    queryFn: getAgentPricingCatalog,
    retry: shouldRetryAgentReadQuery,
  })

  const templates = useMemo(
    () => templatesQuery.data ?? [],
    [templatesQuery.data]
  )

  const activeTemplateId = useMemo(() => {
    if (templates.length === 0) return 0
    if (templates.some((tpl) => tpl.id === selectedTemplateId)) {
      return selectedTemplateId
    }
    return templates[0].id
  }, [templates, selectedTemplateId])

  const selectedTemplate = useMemo(
    () => templates.find((tpl) => tpl.id === activeTemplateId) ?? null,
    [templates, activeTemplateId]
  )

  const rulesQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingTemplateRules(activeTemplateId),
    queryFn: () => getAgentPricingTemplateRules(activeTemplateId),
    enabled: activeTemplateId > 0,
    retry: shouldRetryAgentReadQuery,
  })

  const bindSubUserParams = {
    p: bindPage,
    page_size: bindPageSize,
    keyword: debouncedBindKeyword.trim() || undefined,
  }

  const subUsersForBindQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.subUsers(bindSubUserParams),
    queryFn: () => listAgentSubUsers(bindSubUserParams),
    enabled: Boolean(bindingTpl),
    placeholderData: keepPreviousData,
    retry: shouldRetryAgentReadQuery,
  })

  const serverRulesMap = useMemo(() => {
    const next: Record<string, DraftModelRule> = {}
    for (const rule of rulesQuery.data?.rules ?? []) {
      if (rule.enabled !== 0) {
        next[rule.model_name] = {
          mode: rule.rule_type,
          value: rule.rule_value,
        }
      }
    }
    return next
  }, [rulesQuery.data?.rules])

  const draftRules =
    draftOverrides && draftOverrides.templateId === activeTemplateId
      ? draftOverrides.rules
      : serverRulesMap

  const updateDraftRules = (
    updater: (
      prev: Record<string, DraftModelRule>
    ) => Record<string, DraftModelRule>
  ) => {
    setDraftOverrides((prev) => {
      const base =
        prev && prev.templateId === activeTemplateId
          ? prev.rules
          : serverRulesMap
      return {
        templateId: activeTemplateId,
        rules: updater(base),
      }
    })
  }

  const openCreateTemplate = () => {
    setEditingTpl(null)
    setTplName('')
    setTplDesc('')
    setTplMarkup('1.2')
    setTplDefault(templates.length === 0)
    setTplDialogOpen(true)
  }

  const openEditTemplate = (tpl: AgentPricingTemplateItem) => {
    setEditingTpl(tpl)
    setTplName(tpl.name)
    setTplDesc(tpl.description || '')
    setTplMarkup(tpl.default_markup_ratio || '1.2')
    setTplDefault(tpl.is_default !== 0)
    setTplDialogOpen(true)
  }

  const saveTemplateMutation = useMutation({
    mutationFn: async () => {
      if (!tplName.trim()) {
        throw new Error(t('Template name is required'))
      }
      const markupNum = parsePositiveDecimal(tplMarkup)
      if (
        markupNum === null ||
        markupNum < MIN_DEFAULT_MARKUP_RATIO ||
        markupNum > 100
      ) {
        throw new Error(t('Default markup ratio must be between 1 and 100'))
      }
      if (editingTpl) {
        return updateAgentPricingTemplate(editingTpl.id, {
          name: tplName.trim(),
          description: tplDesc.trim(),
          default_markup_ratio: tplMarkup.trim(),
          is_default: tplDefault,
          version: editingTpl.version,
        })
      }
      return createAgentPricingTemplate({
        name: tplName.trim(),
        description: tplDesc.trim(),
        default_markup_ratio: tplMarkup.trim(),
        is_default: tplDefault,
      })
    },
    meta: { errorToast: false },
    onSuccess: (saved) => {
      toast.success(
        editingTpl ? t('Pricing template updated') : t('Pricing template created')
      )
      setTplDialogOpen(false)
      setSelectedTemplateId(saved.id)
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      if (getServerErrorStatus(err) === 409) {
        void queryClient.invalidateQueries({
          queryKey: AGENT_QUERY_KEYS.pricingTemplates,
        })
      }
      handleServerError(err, t('Failed to save pricing template'))
    },
  })

  const setDefaultMutation = useMutation({
    mutationFn: (tpl: AgentPricingTemplateItem) =>
      updateAgentPricingTemplate(tpl.id, {
        name: tpl.name,
        description: tpl.description,
        default_markup_ratio: tpl.default_markup_ratio,
        is_default: true,
        version: tpl.version,
      }),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Default pricing template updated'))
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      if (getServerErrorStatus(err) === 409) {
        void queryClient.invalidateQueries({
          queryKey: AGENT_QUERY_KEYS.pricingTemplates,
        })
      }
      handleServerError(err, t('Failed to set default template'))
    },
  })

  const deleteTemplateMutation = useMutation({
    mutationFn: (id: number) => deleteAgentPricingTemplate(id),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Pricing template deleted'))
      setDeletingTpl(null)
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to delete pricing template'))
    },
  })

  const batchBindMutation = useMutation({
    mutationFn: async () => {
      if (!bindingTpl || selectedSubUserIds.length === 0) {
        throw new Error(t('Please select at least one customer'))
      }
      return batchBindAgentPricingTemplate(bindingTpl.id, selectedSubUserIds)
    },
    meta: { errorToast: false },
    onSuccess: (res) => {
      toast.success(
        t('Bound {{count}} customers to template', { count: res.affected })
      )
      setBindingTpl(null)
      setSelectedSubUserIds([])
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to bind customers'))
    },
  })

  const catalogItems = useMemo(
    () => catalogQuery.data?.items ?? [],
    [catalogQuery.data?.items]
  )

  const evaluatedRows = useMemo(() => {
    const defaultMarkup = selectedTemplate?.default_markup_ratio ?? '1.0'
    return catalogItems.map((item) => {
      const draft = draftRules[item.model_name] ?? {
        mode: 'default' as RetailRuleMode,
        value: '',
      }
      const evaluation = evaluateRetailRule({
        mode: draft.mode,
        ruleValue: draft.value,
        platformModelPrice: item.platform_model_price,
        supportsFixedPrice: item.supports_fixed_price,
        wholesaleEffRatio: item.wholesale_eff_ratio,
        defaultMarkupRatio: defaultMarkup,
      })
      return { item, draft, evaluation }
    })
  }, [catalogItems, draftRules, selectedTemplate])

  const invalidCount = useMemo(
    () => evaluatedRows.filter((row) => !row.evaluation.valid).length,
    [evaluatedRows]
  )

  const costFloorCount = useMemo(
    () => catalogItems.filter((item) => item.cost_floor_triggered).length,
    [catalogItems]
  )

  const filteredRows = useMemo(() => {
    const q = modelSearch.trim().toLowerCase()
    if (!q) return evaluatedRows
    return evaluatedRows.filter((row) =>
      row.item.model_name.toLowerCase().includes(q)
    )
  }, [evaluatedRows, modelSearch])

  const saveRulesMutation = useMutation({
    mutationFn: async () => {
      if (!selectedTemplate) {
        throw new Error(t('Please select a pricing template'))
      }
      if (rulesQuery.isError || !rulesQuery.data) {
        throw new Error(t('Failed to load pricing rules'))
      }
      if (invalidCount > 0) {
        throw new Error(
          t('Please resolve all price inversion or validation errors first')
        )
      }
      const payloadRules: AgentPriceRuleInput[] = []
      for (const row of evaluatedRows) {
        if (row.draft.mode !== 'default') {
          payloadRules.push({
            model_name: row.item.model_name,
            rule_type: row.draft.mode,
            rule_value: row.draft.value.trim(),
            enabled: 1,
          })
        }
      }
      return updateAgentPricingTemplateRules(selectedTemplate.id, payloadRules)
    },
    meta: { errorToast: false },
    onSuccess: () => {
      setDraftOverrides(null)
      toast.success(t('Retail price book saved'))
      void queryClient.invalidateQueries({ queryKey: AGENT_QUERY_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to save price book'))
    },
  })

  if (templatesQuery.isLoading || catalogQuery.isLoading) {
    return <LoadingState />
  }

  if (templatesQuery.isError || catalogQuery.isError) {
    return (
      <ErrorState
        onRetry={() => {
          void templatesQuery.refetch()
          void catalogQuery.refetch()
        }}
      />
    )
  }

  return (
    <>
      <div className='grid gap-4 lg:grid-cols-[320px_minmax(0,1fr)]'>
        <Card className='h-fit'>
          <CardHeader className='flex flex-row items-center justify-between gap-2 pb-3'>
            <CardTitle className='text-sm font-semibold'>
              {t('Pricing Templates')}
            </CardTitle>
            <Button
              type='button'
              size='sm'
              disabled={props.readOnly}
              onClick={openCreateTemplate}
            >
              <Plus className='size-3.5' aria-hidden='true' />
              {t('New')}
            </Button>
          </CardHeader>
          <CardContent className='space-y-2'>
            {templates.length === 0 ? (
              <EmptyState
                bordered
                className='min-h-[160px]'
                title={t('No pricing templates')}
                description={t('Create a template to configure retail markups.')}
              />
            ) : (
              templates.map((tpl) => {
                const isSelected = tpl.id === activeTemplateId
                const isDefault = tpl.is_default !== 0
                const canDelete =
                  !props.readOnly && !isDefault && tpl.bound_sub_users === 0
                return (
                  <div
                    key={tpl.id}
                    className={cn(
                      'rounded-lg border p-3 transition-colors',
                      isSelected
                        ? 'border-primary bg-primary/5'
                        : 'hover:bg-muted/40'
                    )}
                  >
                    <button
                      type='button'
                      className='w-full text-left'
                      onClick={() => setSelectedTemplateId(tpl.id)}
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <span className='truncate font-medium'>
                          {formatTemplateDisplayName(tpl.name, t)}
                        </span>
                        <div className='flex shrink-0 items-center gap-1'>
                          {isDefault && (
                            <Badge variant='secondary' className='text-[10px]'>
                              {t('Default')}
                            </Badge>
                          )}
                          <Badge variant='outline' className='font-mono text-[10px]'>
                            v{tpl.version}
                          </Badge>
                        </div>
                      </div>
                      {tpl.description && (
                        <p className='text-muted-foreground mt-1 line-clamp-2 text-xs'>
                          {formatTemplateDisplayDescription(tpl.description, t)}
                        </p>
                      )}
                      <div className='text-muted-foreground mt-2 flex flex-wrap gap-x-3 gap-y-1 text-xs tabular-nums'>
                        <span>
                          {t('Markup')}:{' '}
                          <strong className='text-foreground'>
                            {formatRatioNumber(tpl.default_markup_ratio)}x
                          </strong>
                        </span>
                        <span>
                          {t('Bound Customers: {{count}}', {
                            count: formatNumber(tpl.bound_sub_users, locale),
                          })}
                        </span>
                        <span>
                          {t('Overrides')}:{' '}
                          {formatNumber(tpl.rule_count, locale)}
                        </span>
                      </div>
                    </button>

                    <div className='mt-2.5 flex flex-wrap gap-1 border-t pt-2'>
                      <Button
                        type='button'
                        size='sm'
                        variant='ghost'
                        className='h-7 px-2 text-xs'
                        disabled={props.readOnly}
                        onClick={() => openEditTemplate(tpl)}
                      >
                        <Edit3 className='size-3' aria-hidden='true' />
                        {t('Edit')}
                      </Button>
                      {!isDefault && (
                        <Button
                          type='button'
                          size='sm'
                          variant='ghost'
                          className='h-7 px-2 text-xs'
                          disabled={
                            props.readOnly || setDefaultMutation.isPending
                          }
                          onClick={() => setDefaultMutation.mutate(tpl)}
                        >
                          <Star className='size-3' aria-hidden='true' />
                          {t('Set Default')}
                        </Button>
                      )}
                      <Button
                        type='button'
                        size='sm'
                        variant='ghost'
                        className='h-7 px-2 text-xs'
                        disabled={props.readOnly}
                        onClick={() => {
                          setBindingTpl(tpl)
                          setSelectedSubUserIds([])
                          setBindKeyword('')
                          setBindPage(1)
                        }}
                      >
                        <Users className='size-3' aria-hidden='true' />
                        {t('Bind')}
                      </Button>
                      <Button
                        type='button'
                        size='sm'
                        variant='ghost'
                        className='text-destructive h-7 px-2 text-xs'
                        disabled={!canDelete}
                        title={
                          canDelete
                            ? t('Delete Template')
                            : t(
                                'Cannot delete default template or a template with bound customers'
                              )
                        }
                        onClick={() => setDeletingTpl(tpl)}
                      >
                        <Trash2 className='size-3' aria-hidden='true' />
                      </Button>
                    </div>
                  </div>
                )
              })
            )}
          </CardContent>
        </Card>

        <Card className='min-w-0'>
          <CardHeader className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
            <div>
              <CardTitle className='text-base'>
                {selectedTemplate
                  ? t('Price Book · {{name}}', {
                      name: formatTemplateDisplayName(selectedTemplate.name, t),
                    })
                  : t('Model Price Book')}
              </CardTitle>
              <p className='text-muted-foreground mt-0.5 text-xs'>
                {t('Default Wholesale Ratio')}:{' '}
                <strong className='font-mono'>
                  {formatRatioNumber(
                    catalogQuery.data?.effective_default_wholesale_ratio ??
                      catalogQuery.data?.default_wholesale_ratio
                  )}
                  x
                </strong>
                {selectedTemplate && (
                  <>
                    {' '}
                    · {t('Default Markup')}:{' '}
                    <strong className='font-mono'>
                      {formatRatioNumber(selectedTemplate.default_markup_ratio)}x
                    </strong>
                  </>
                )}
              </p>
            </div>

            {selectedTemplate && (
              <Button
                type='button'
                size='sm'
                disabled={
                  props.readOnly ||
                  invalidCount > 0 ||
                  saveRulesMutation.isPending ||
                  rulesQuery.isLoading ||
                  rulesQuery.isError ||
                  !rulesQuery.data
                }
                onClick={() => saveRulesMutation.mutate()}
              >
                <Save className='size-3.5' aria-hidden='true' />
                {saveRulesMutation.isPending
                  ? t('Saving...')
                  : t('Save Price Book')}
              </Button>
            )}
          </CardHeader>

          <CardContent className='space-y-4'>
            <Alert>
              <Info className='size-4' aria-hidden='true' />
              <AlertTitle>{t('Pricing & Profit Protection')}</AlertTitle>
              <AlertDescription>
                {t(
                  'Your wholesale price = platform base price × your wholesale ratio. After markup, customer price = your wholesale price × markup ratio. Retail price must always stay at or above your wholesale cost; fixed USD pricing is available for per-call models.'
                )}
              </AlertDescription>
            </Alert>

            {costFloorCount > 0 && (
              <Alert variant='destructive'>
                <AlertTriangle className='size-4' aria-hidden='true' />
                <AlertTitle>
                  {t(
                    'Cost Floor Active on {{count}} model(s) (0% Margin)',
                    { count: costFloorCount }
                  )}
                </AlertTitle>
                <AlertDescription>
                  {t(
                    'Your upstream wholesale cost increased above one or more retail prices. Runtime protection floors billing at wholesale cost (0% profit) until you raise your retail prices above wholesale cost.'
                  )}
                </AlertDescription>
              </Alert>
            )}

            {invalidCount > 0 && (
              <Alert variant='destructive'>
                <AlertTriangle className='size-4' aria-hidden='true' />
                <AlertTitle>
                  {t('{{count}} model rule(s) have errors or price inversion', {
                    count: invalidCount,
                  })}
                </AlertTitle>
                <AlertDescription>
                  {t(
                    'Increase the retail price/ratio above wholesale cost or switch back to Default Markup before saving.'
                  )}
                </AlertDescription>
              </Alert>
            )}

            {!selectedTemplate && (
              <EmptyState
                bordered
                title={t('Select or create a pricing template')}
              />
            )}
            {selectedTemplate && rulesQuery.isLoading && <LoadingState />}
            {selectedTemplate && !rulesQuery.isLoading && rulesQuery.isError && (
              <ErrorState onRetry={() => void rulesQuery.refetch()} />
            )}
            {selectedTemplate &&
              !rulesQuery.isLoading &&
              !rulesQuery.isError &&
              rulesQuery.data && (
              <>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div className='relative w-full max-w-xs'>
                    <Search
                      className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2'
                      aria-hidden='true'
                    />
                    <Input
                      className='pl-8'
                      value={modelSearch}
                      onChange={(e) => setModelSearch(e.target.value)}
                      placeholder={t('Filter models...')}
                    />
                  </div>
                  <p className='text-muted-foreground text-xs md:hidden'>
                    {t('Swipe horizontally to edit rule types and retail prices')}
                  </p>
                </div>

                <div className='overflow-x-auto rounded-lg border'>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('Model')}</TableHead>
                        <TableHead className='text-right'>
                          {t('Platform Base')}
                        </TableHead>
                        <TableHead className='text-right'>
                          {t('My Wholesale')}
                        </TableHead>
                        <TableHead className='w-40'>{t('Rule Type')}</TableHead>
                        <TableHead className='w-36'>
                          {t('Retail Input')}
                        </TableHead>
                        <TableHead className='text-right'>
                          {t('Effective Retail & Margin')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {filteredRows.length === 0 ? (
                        <TableRow>
                          <TableCell
                            colSpan={6}
                            className='text-muted-foreground h-24 text-center'
                          >
                            {t('No matching models')}
                          </TableCell>
                        </TableRow>
                      ) : (
                        filteredRows.map(({ item, draft, evaluation }) => {
                          let inputPlaceholder = t('Ratio')
                          if (draft.mode === 'default') {
                            inputPlaceholder = t('Auto')
                          } else if (draft.mode === 'fixed_price') {
                            inputPlaceholder = 'USD'
                          }

                          return (
                            <TableRow
                              key={item.model_name}
                              className={
                                !evaluation.valid || item.cost_floor_triggered
                                  ? 'bg-destructive/5'
                                  : undefined
                              }
                            >
                              <TableCell>
                                <div className='flex flex-wrap items-center gap-1.5'>
                                  <span className='font-mono text-xs font-medium'>
                                    {item.model_name}
                                  </span>
                                  {item.cost_floor_triggered && (
                                    <Badge
                                      variant='destructive'
                                      className='text-[10px]'
                                    >
                                      {t('Cost Floor Active (0% Margin)')}
                                    </Badge>
                                  )}
                                </div>
                                <div className='text-muted-foreground text-[11px]'>
                                  {item.supports_fixed_price
                                    ? t('Fixed-price model')
                                    : t('Token / tiered model')}
                                </div>
                              </TableCell>
                              <TableCell className='text-right font-mono text-xs tabular-nums'>
                                {item.platform_model_price > 0
                                  ? `$${formatRatioNumber(item.platform_model_price, 6)}`
                                  : `${formatRatioNumber(item.platform_model_ratio, 4)}x`}
                              </TableCell>
                              <TableCell className='text-right font-mono text-xs tabular-nums'>
                                <div>
                                  {formatRatioNumber(item.wholesale_eff_ratio)}x
                                </div>
                                {item.supports_fixed_price &&
                                  item.platform_model_price > 0 && (
                                    <div className='text-muted-foreground text-[11px]'>
                                      $
                                      {formatRatioNumber(
                                        item.platform_model_price *
                                          evaluation.wholesaleEffRatio,
                                        6
                                      )}
                                    </div>
                                  )}
                              </TableCell>
                              <TableCell>
                                <Select
                                  disabled={props.readOnly}
                                  value={draft.mode}
                                  items={ruleModeItems}
                                  onValueChange={(nextMode) => {
                                    if (!nextMode) return
                                    const mode = nextMode as RetailRuleMode
                                    updateDraftRules((prev) => {
                                      if (mode === 'default') {
                                        const copy = { ...prev }
                                        delete copy[item.model_name]
                                        return copy
                                      }
                                      const defaultMarkup =
                                        parsePositiveDecimal(
                                          selectedTemplate.default_markup_ratio
                                        ) ?? 1.2
                                      const suggested =
                                        mode === 'fixed_price' &&
                                        item.platform_model_price > 0
                                          ? roundUpFixedPrice(
                                              item.platform_model_price *
                                                evaluation.wholesaleEffRatio *
                                                defaultMarkup
                                            )
                                          : formatRatioNumber(
                                              evaluation.wholesaleEffRatio *
                                                defaultMarkup,
                                              4
                                            )
                                      const prevRule = prev[item.model_name]
                                      return {
                                        ...prev,
                                        [item.model_name]: {
                                          mode,
                                          value:
                                            prevRule &&
                                            prevRule.mode === mode &&
                                            prevRule.value
                                              ? prevRule.value
                                              : suggested,
                                        },
                                      }
                                    })
                                  }}
                                >
                                  <SelectTrigger className='w-full'>
                                    <SelectValue>
                                      {ruleModeItems[draft.mode] ??
                                        t('Default Markup')}
                                    </SelectValue>
                                  </SelectTrigger>
                                  <SelectContent>
                                    <SelectItem value='default'>
                                      {t('Default Markup')}
                                    </SelectItem>
                                    <SelectItem value='ratio'>
                                      {t('Custom Ratio')}
                                    </SelectItem>
                                    <SelectItem
                                      value='fixed_price'
                                      disabled={!item.supports_fixed_price}
                                    >
                                      {t('Fixed Price (USD)')}
                                    </SelectItem>
                                  </SelectContent>
                                </Select>
                              </TableCell>
                              <TableCell>
                                <Input
                                  type='number'
                                  step='0.0001'
                                  min='0'
                                  disabled={
                                    props.readOnly || draft.mode === 'default'
                                  }
                                  value={
                                    draft.mode === 'default' ? '' : draft.value
                                  }
                                  placeholder={inputPlaceholder}
                                  aria-invalid={!evaluation.valid}
                                  className={cn(
                                    !evaluation.valid &&
                                      'border-destructive focus-visible:border-destructive focus-visible:ring-destructive/30'
                                  )}
                                  onChange={(e) => {
                                    const val = e.target.value
                                    updateDraftRules((prev) => ({
                                      ...prev,
                                      [item.model_name]: {
                                        mode: draft.mode,
                                        value: val,
                                      },
                                    }))
                                  }}
                                />
                              </TableCell>
                              <TableCell className='text-right text-xs tabular-nums'>
                                {evaluation.valid &&
                                evaluation.retailEffRatio !== null &&
                                evaluation.marginPercent !== null ? (
                                  (() => {
                                    const isFixedCall =
                                      item.quota_type === 1 &&
                                      item.platform_model_price > 0
                                    if (isFixedCall) {
                                      const retailCallUsd =
                                        item.platform_model_price *
                                        evaluation.retailEffRatio
                                      const wholesaleCallUsd =
                                        item.platform_model_price *
                                        evaluation.wholesaleEffRatio
                                      const netProfitUsd = Math.max(
                                        0,
                                        retailCallUsd - wholesaleCallUsd
                                      )
                                      return (
                                        <div className='space-y-0.5'>
                                          <div className='font-mono text-sm font-semibold'>
                                            $
                                            {formatRatioNumber(
                                              retailCallUsd,
                                              6
                                            )}{' '}
                                            <span className='text-muted-foreground text-[11px] font-normal'>
                                              / {t('call')}
                                            </span>
                                          </div>
                                          <div className='text-success text-[11px]'>
                                            +$
                                            {formatRatioNumber(netProfitUsd, 6)}{' '}
                                            / {t('call')} ·{' '}
                                            {evaluation.marginPercent.toFixed(1)}
                                            % {t('Margin')}
                                          </div>
                                          <div className='text-muted-foreground font-mono text-[10px]'>
                                            {formatRatioNumber(
                                              evaluation.retailEffRatio
                                            )}
                                            x
                                          </div>
                                        </div>
                                      )
                                    }
                                    const usdPer1MInput =
                                      item.platform_model_ratio > 0
                                        ? (1_000_000 / quotaPerUnit) *
                                          item.platform_model_ratio *
                                          evaluation.retailEffRatio
                                        : null
                                    return (
                                      <div className='space-y-0.5'>
                                        {usdPer1MInput !== null ? (
                                          <div className='font-mono font-semibold'>
                                            ~$
                                            {formatRatioNumber(
                                              usdPer1MInput,
                                              4
                                            )}{' '}
                                            <span className='text-muted-foreground text-[11px] font-normal'>
                                              / 1M {t('input tokens')}
                                            </span>
                                          </div>
                                        ) : null}
                                        <div className='font-mono text-[11px]'>
                                          {formatRatioNumber(
                                            evaluation.retailEffRatio
                                          )}
                                          x
                                        </div>
                                        <div className='text-success text-[11px]'>
                                          {t('Margin')}:{' '}
                                          {evaluation.marginPercent.toFixed(1)}%
                                        </div>
                                      </div>
                                    )
                                  })()
                                ) : (
                                  <div className='text-destructive font-medium'>
                                    {t(
                                      evaluation.errorKey ??
                                        'Retail price cannot be lower than wholesale price'
                                    )}
                                  </div>
                                )}
                              </TableCell>
                            </TableRow>
                          )
                        })
                      )}
                    </TableBody>
                  </Table>
                </div>
              </>
            )}
          </CardContent>
        </Card>
      </div>

      <Dialog
        open={tplDialogOpen}
        onOpenChange={setTplDialogOpen}
        title={
          editingTpl
            ? t('Edit Pricing Template')
            : t('Create Pricing Template')
        }
        description={
          editingTpl
            ? t(
                'Changes are automatically verified on save to prevent concurrent overwrites.'
              )
            : t('Define default markup ratio over your wholesale price.')
        }
        contentClassName='sm:max-w-md'
        bodyClassName='space-y-4'
        footer={
          <>
            <Button
              type='button'
              variant='outline'
              onClick={() => setTplDialogOpen(false)}
              disabled={saveTemplateMutation.isPending}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='button'
              onClick={() => saveTemplateMutation.mutate()}
              disabled={saveTemplateMutation.isPending}
            >
              {saveTemplateMutation.isPending ? t('Saving...') : t('Save')}
            </Button>
          </>
        }
      >
        <div className='space-y-1.5'>
          <Label htmlFor='tpl-name'>{t('Template Name')}</Label>
          <Input
            id='tpl-name'
            value={tplName}
            onChange={(e) => setTplName(e.target.value)}
            placeholder={t('e.g. Standard Retail')}
          />
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='tpl-markup'>
            {t('Default Markup Ratio (>= 1.0)')}
          </Label>
          <Input
            id='tpl-markup'
            type='number'
            min='1'
            max='100'
            step='0.01'
            value={tplMarkup}
            onChange={(e) => setTplMarkup(e.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {t('Applied to models without custom overrides (e.g. 1.2 = +20% markup over wholesale).')}
          </p>
        </div>
        <div className='space-y-1.5'>
          <Label htmlFor='tpl-desc'>{t('Description')}</Label>
          <Textarea
            id='tpl-desc'
            rows={2}
            value={tplDesc}
            onChange={(e) => setTplDesc(e.target.value)}
          />
        </div>
        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
          <Label htmlFor='tpl-default'>{t('Set as Default Template')}</Label>
          <Switch
            id='tpl-default'
            checked={tplDefault}
            disabled={Boolean(editingTpl && editingTpl.is_default !== 0)}
            onCheckedChange={setTplDefault}
          />
        </div>
      </Dialog>

      <Dialog
        open={Boolean(bindingTpl)}
        onOpenChange={(open) => {
          if (!open) {
            setBindingTpl(null)
            setBindKeyword('')
            setBindPage(1)
          }
        }}
        title={t('Batch Bind Customers to Template')}
        description={
          bindingTpl ? formatTemplateDisplayName(bindingTpl.name, t) : ''
        }
        contentClassName='sm:max-w-lg'
        contentHeight='min(65vh, 520px)'
        bodyClassName='space-y-3'
        footer={
          <>
            <Button
              type='button'
              variant='outline'
              onClick={() => {
                setBindingTpl(null)
                setBindKeyword('')
                setBindPage(1)
              }}
              disabled={batchBindMutation.isPending}
            >
              {t('Cancel')}
            </Button>
            <Button
              type='button'
              onClick={() => batchBindMutation.mutate()}
              disabled={
                batchBindMutation.isPending || selectedSubUserIds.length === 0
              }
            >
              {batchBindMutation.isPending
                ? t('Binding...')
                : t('Bind {{count}} Customers', {
                    count: selectedSubUserIds.length,
                  })}
            </Button>
          </>
        }
      >
        <div className='relative'>
          <Search
            className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2'
            aria-hidden='true'
          />
          <Input
            className='pl-8'
            value={bindKeyword}
            onChange={(e) => {
              setBindKeyword(e.target.value)
              setBindPage(1)
            }}
            placeholder={t('Search customers by username or remark...')}
          />
        </div>

        {subUsersForBindQuery.isLoading && <LoadingState />}
        {!subUsersForBindQuery.isLoading && subUsersForBindQuery.isError && (
          <ErrorState onRetry={() => void subUsersForBindQuery.refetch()} />
        )}
        {!subUsersForBindQuery.isLoading &&
          !subUsersForBindQuery.isError &&
          (subUsersForBindQuery.data?.items ?? []).length === 0 && (
            <EmptyState
              className='min-h-[140px]'
              title={t('No customers available')}
            />
          )}
        {!subUsersForBindQuery.isLoading &&
          !subUsersForBindQuery.isError &&
          (subUsersForBindQuery.data?.items ?? []).length > 0 && (
            <div
              className={
                subUsersForBindQuery.isPlaceholderData
                  ? 'space-y-3 opacity-60 transition-opacity'
                  : 'space-y-3'
              }
            >
              <div className='space-y-2'>
                {(subUsersForBindQuery.data?.items ?? []).map((sub) => {
                  const checked = selectedSubUserIds.includes(sub.user_id)
                  return (
                    <label
                      key={sub.user_id}
                      className='hover:bg-muted/40 flex cursor-pointer items-center justify-between gap-3 rounded-lg border px-3 py-2 text-sm'
                    >
                      <div className='flex items-center gap-2.5'>
                        <Checkbox
                          checked={checked}
                          onCheckedChange={(next) => {
                            setSelectedSubUserIds((prev) => {
                              if (!next) {
                                return prev.filter((id) => id !== sub.user_id)
                              }
                              return prev.includes(sub.user_id)
                                ? prev
                                : [...prev, sub.user_id]
                            })
                          }}
                        />
                        <div>
                          <div className='font-medium'>{sub.username}</div>
                          <div className='text-muted-foreground text-xs'>
                            #{sub.user_id}
                            {sub.remark ? ` · ${sub.remark}` : ''}
                          </div>
                        </div>
                      </div>
                      {sub.pricing_template_id === bindingTpl?.id && (
                        <Badge variant='secondary' className='text-[10px]'>
                          {t('Current')}
                        </Badge>
                      )}
                    </label>
                  )
                })}
              </div>
              <ServerPagination
                page={bindPage}
                pageSize={bindPageSize}
                total={subUsersForBindQuery.data?.total ?? 0}
                onPageChange={setBindPage}
                onPageSizeChange={setBindPageSize}
              />
            </div>
          )}
      </Dialog>

      <ConfirmDialog
        open={Boolean(deletingTpl)}
        onOpenChange={(open) => {
          if (!open) setDeletingTpl(null)
        }}
        title={t('Delete Pricing Template')}
        desc={t(
          'Delete pricing template "{{name}}"? All model overrides inside this template will be removed.',
          { name: deletingTpl?.name ?? '' }
        )}
        destructive
        confirmText={t('Delete')}
        isLoading={deleteTemplateMutation.isPending}
        handleConfirm={() => {
          if (deletingTpl) deleteTemplateMutation.mutate(deletingTpl.id)
        }}
      />
    </>
  )
}
