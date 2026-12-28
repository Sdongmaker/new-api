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
import {
  Check,
  ChevronDown,
  ChevronUp,
  Compass,
  ExternalLink,
  Globe,
  LayoutTemplate,
  Palette,
  Plus,
  RotateCcw,
  Save,
  ShieldCheck,
  Trash2,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { THEME_PRESETS, type ThemeRadius } from '@/lib/theme-customization'
import { cn } from '@/lib/utils'

import {
  getAgentSiteConfig,
  listAgentPricingTemplates,
  updateAgentSiteConfig,
} from '../api'
import { AgentPortalPreviewCard } from '../components/agent-portal-preview-card'
import { AgentSafeFooter } from '../components/agent-safe-footer'
import { AgentSafeMarkdown } from '../components/agent-safe-markdown'
import { AGENT_QUERY_KEYS } from '../constants'
import {
  extractAgentServerConflict,
  formatTemplateDisplayName,
  parseQuotaFromInput,
  shouldRetryAgentReadQuery,
} from '../lib/helpers'
import {
  AGENT_PORTAL_OPTIONAL_SIDEBAR_MODULES,
  getContrastRatio,
  isValidHexColor,
  isValidRecommendedModel,
  normalizePortalConfig,
  pickContrastForeground,
  validateHttpsPortalUrl,
} from '../lib/portal-theme'
import type {
  AgentPortalColorMode,
  AgentPortalConfig,
  AgentPortalHomeMode,
  AgentPortalOptionalSidebarModule,
  AgentPortalScenario,
  AgentPortalSidebarPreset,
} from '../types'

interface AgentSiteConfigTabProps {
  readOnly: boolean
}

interface SiteConfigFormDraft {
  brandName?: string
  logoUrl?: string
  footerHtml?: string
  contactInfo?: string
  allowSelfRegister?: boolean
  defaultTemplateId?: string
  welcomeQuotaUsd?: string
  enforceApiHostIsolation?: boolean
  portalConfig?: AgentPortalConfig
}

const RADIUS_OPTIONS: { value: ThemeRadius; labelKey: string }[] = [
  { value: 'default', labelKey: 'Auto' },
  { value: 'none', labelKey: '0' },
  { value: 'sm', labelKey: '0.3' },
  { value: 'md', labelKey: '0.5' },
  { value: 'lg', labelKey: '0.75' },
  { value: 'xl', labelKey: '1.0' },
]

const HIGHLIGHT_SLOT_KEYS = [
  'highlight-slot-1',
  'highlight-slot-2',
  'highlight-slot-3',
  'highlight-slot-4',
] as const

const OPTIONAL_MODULE_LABELS: Record<
  AgentPortalOptionalSidebarModule,
  string
> = {
  playground: 'Playground',
  chat: 'Chat Presets',
  audit: 'Audit Logs',
  midjourney: 'Drawing Logs',
  task: 'Task Logs',
}

export function AgentSiteConfigTab(props: AgentSiteConfigTabProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const { currency } = useSystemConfig()
  const quotaPerUnit = currency.quotaPerUnit || 500000

  const [draft, setDraft] = useState<SiteConfigFormDraft>({})
  const [brandConflictError, setBrandConflictError] = useState<string | null>(
    null
  )
  const [resetDialogOpen, setResetDialogOpen] = useState(false)
  const [advancedBrandOpen, setAdvancedBrandOpen] = useState(false)
  const [advancedNavOpen, setAdvancedNavOpen] = useState(false)

  const configQuery = useQuery({
    queryKey: AGENT_QUERY_KEYS.siteConfig,
    queryFn: getAgentSiteConfig,
    retry: shouldRetryAgentReadQuery,
  })

  const { data: templates = [] } = useQuery({
    queryKey: AGENT_QUERY_KEYS.pricingTemplates,
    queryFn: listAgentPricingTemplates,
    retry: shouldRetryAgentReadQuery,
  })

  const templateItems = useMemo<Record<string, string>>(() => {
    const items: Record<string, string> = {
      '0': t('None (Default Markup)'),
    }
    for (const tpl of templates) {
      const displayName = formatTemplateDisplayName(tpl.name, t)
      items[String(tpl.id)] = tpl.is_default
        ? `${displayName} (${t('Default')})`
        : displayName
    }
    return items
  }, [t, templates])

  const colorModeItems = useMemo<Record<string, string>>(
    () => ({
      system: t('System'),
      light: t('Light'),
      dark: t('Dark'),
    }),
    [t]
  )

  const radiusItems = useMemo<Record<string, string>>(() => {
    const items: Record<string, string> = {}
    for (const opt of RADIUS_OPTIONS) {
      items[opt.value] =
        opt.value === 'default' ? t('System default') : opt.labelKey
    }
    return items
  }, [t])

  const homeModeItems = useMemo<Record<string, string>>(
    () => ({
      default_branded: t('Default Branded Landing Page'),
      structured: t('Structured Agent Portal Home'),
      redirect_login: t('Redirect Visitors Directly to Sign-In'),
    }),
    [t]
  )

  const sidebarPresetItems = useMemo<Record<string, string>>(
    () => ({
      standard: t('Standard'),
      image_focus: t('Image Distribution Focus'),
      minimal: t('Minimal API Only'),
    }),
    [t]
  )

  const scenarioItems = useMemo<Record<string, string>>(
    () => ({
      general: t('General'),
      image: t('Image Generation'),
      chat: t('Chat'),
    }),
    [t]
  )

  const cfgData = configQuery.data
  const basePortalConfig = useMemo(
    () => normalizePortalConfig(cfgData?.portal_config),
    [cfgData?.portal_config]
  )

  const brandName = draft.brandName ?? cfgData?.brand_name ?? ''
  const logoUrl = draft.logoUrl ?? cfgData?.logo_url ?? ''
  const footerHtml = draft.footerHtml ?? cfgData?.footer_html ?? ''
  const contactInfo = draft.contactInfo ?? cfgData?.contact_info ?? ''
  const allowSelfRegister =
    draft.allowSelfRegister ??
    (cfgData ? cfgData.allow_self_register !== 0 : true)
  const defaultTemplateId =
    draft.defaultTemplateId ?? String(cfgData?.default_template_id || 0)
  const welcomeQuotaUsd =
    draft.welcomeQuotaUsd ??
    (cfgData && cfgData.register_welcome_quota > 0
      ? String(cfgData.register_welcome_quota / quotaPerUnit)
      : '0')
  const enforceApiHostIsolation =
    draft.enforceApiHostIsolation ??
    (cfgData ? cfgData.enforce_api_host_isolation !== 0 : false)
  const portalConfig = draft.portalConfig ?? basePortalConfig

  const hasUnsavedChanges = Object.keys(draft).length > 0

  const updatePortal = (
    updater: (prev: AgentPortalConfig) => AgentPortalConfig
  ) => {
    setDraft((prev) => ({
      ...prev,
      portalConfig: updater(prev.portalConfig ?? basePortalConfig),
    }))
  }

  const parsedWelcomeQuota =
    welcomeQuotaUsd.trim() === ''
      ? 0
      : (parseQuotaFromInput(welcomeQuotaUsd, 'usd', quotaPerUnit) ?? -1)

  const primaryHex = portalConfig.theme.primary_color.trim()
  const primaryHexValid = primaryHex === '' || isValidHexColor(primaryHex)
  const recommendedModelValid = isValidRecommendedModel(
    portalConfig.api_guide.recommended_model
  )
  const presetImpliedHidden = useMemo(() => {
    const set = new Set<AgentPortalOptionalSidebarModule>()
    if (portalConfig.navigation.sidebar_preset === 'image_focus') {
      set.add('chat')
    } else if (portalConfig.navigation.sidebar_preset === 'minimal') {
      for (const m of AGENT_PORTAL_OPTIONAL_SIDEBAR_MODULES) {
        set.add(m)
      }
    }
    return set
  }, [portalConfig.navigation.sidebar_preset])
  const contrastInfo = useMemo(() => {
    if (!primaryHex || !isValidHexColor(primaryHex)) return null
    const fg = pickContrastForeground(primaryHex)
    const ratio = getContrastRatio(primaryHex, fg)
    return { fg, ratio: ratio.toFixed(1) }
  }, [primaryHex])

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (!validateHttpsPortalUrl(logoUrl)) {
        throw new Error(t('Logo URL must be a valid HTTPS URL'))
      }
      if (!validateHttpsPortalUrl(portalConfig.branding.favicon_url)) {
        throw new Error(t('Favicon URL must be a valid HTTPS URL'))
      }
      if (!validateHttpsPortalUrl(portalConfig.branding.docs_url)) {
        throw new Error(t('Documentation URL must be a valid HTTPS URL'))
      }
      if (!primaryHexValid) {
        throw new Error(t('Primary color must be a valid 6-digit hex color'))
      }
      if (!recommendedModelValid) {
        throw new Error(t('Invalid recommended model name'))
      }
      if (parsedWelcomeQuota < 0) {
        throw new Error(t('Welcome quota must be non-negative'))
      }
      for (const item of portalConfig.content.highlights) {
        if (!item.title.trim() || !item.description.trim()) {
          throw new Error(t('Highlight title and description are required'))
        }
      }
      return updateAgentSiteConfig({
        brand_name: brandName.trim(),
        logo_url: logoUrl.trim(),
        footer_html: footerHtml,
        contact_info: contactInfo.trim(),
        allow_self_register: allowSelfRegister ? 1 : 0,
        default_template_id: Number(defaultTemplateId),
        register_welcome_quota: parsedWelcomeQuota,
        enforce_api_host_isolation: enforceApiHostIsolation ? 1 : 0,
        portal_config: {
          ...portalConfig,
          theme: {
            ...portalConfig.theme,
            primary_color: primaryHex.toLowerCase(),
          },
          branding: {
            ...portalConfig.branding,
            favicon_url: portalConfig.branding.favicon_url.trim(),
            docs_url: portalConfig.branding.docs_url.trim(),
          },
        },
      })
    },
    meta: { errorToast: false },
    onSuccess: () => {
      setDraft({})
      setBrandConflictError(null)
      const siteUrl = configQuery.data?.subdomain_url
      toast.success(
        t('Domain and portal branding settings saved'),
        siteUrl
          ? {
              action: {
                label: t('Open My Site'),
                onClick: () =>
                  window.open(siteUrl, '_blank', 'noopener,noreferrer'),
              },
            }
          : undefined
      )
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.siteConfig,
      })
      void queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
      void queryClient.invalidateQueries({ queryKey: ['notice'] })
      void queryClient.invalidateQueries({ queryKey: ['about-content'] })
    },
    onError: (err) => {
      const conflict = extractAgentServerConflict(err)
      if (conflict?.field === 'brand_name') {
        setBrandConflictError(conflict.message)
      }
      handleServerError(err, t('Failed to save site configuration'))
    },
  })

  const resetPortalMutation = useMutation({
    mutationFn: () => updateAgentSiteConfig({ reset_portal_config: true }),
    meta: { errorToast: false },
    onSuccess: () => {
      setDraft((prev) => {
        const next = { ...prev }
        delete next.portalConfig
        return next
      })
      setResetDialogOpen(false)
      toast.success(t('Portal appearance reset to default'))
      void queryClient.invalidateQueries({
        queryKey: AGENT_QUERY_KEYS.siteConfig,
      })
      void queryClient.invalidateQueries({ queryKey: STATUS_QUERY_KEY })
      void queryClient.invalidateQueries({ queryKey: ['notice'] })
      void queryClient.invalidateQueries({ queryKey: ['about-content'] })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to reset portal appearance'))
    },
  })

  if (configQuery.isLoading) {
    return <LoadingState />
  }

  if (configQuery.isError || !configQuery.data) {
    return <ErrorState onRetry={() => void configQuery.refetch()} />
  }

  const cfg = configQuery.data

  const toggleHiddenModule = (
    mod: AgentPortalOptionalSidebarModule,
    checked: boolean
  ) => {
    updatePortal((prev) => {
      const next = new Set(prev.navigation.hidden_sidebar_modules)
      if (checked) {
        next.add(mod)
      } else {
        next.delete(mod)
      }
      return {
        ...prev,
        navigation: {
          ...prev.navigation,
          hidden_sidebar_modules: [...next].sort(),
        },
      }
    })
  }

  return (
    <div className='space-y-4'>
      {/* Subdomain URL & API Base URL cards */}
      <div className='grid gap-4 md:grid-cols-2'>
        <Card>
          <CardHeader className='pb-2'>
            <CardTitle className='flex items-center gap-2 text-sm'>
              <Globe className='size-4' aria-hidden='true' />
              {t('Dedicated Subdomain Portal')}
            </CardTitle>
            <CardDescription>
              {t(
                'Share this URL with your customers for login and self-registration.'
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className='flex flex-wrap items-center justify-between gap-2'>
            <code className='bg-muted rounded px-2 py-1 text-sm break-all'>
              {cfg.subdomain_url}
            </code>
            <div className='flex shrink-0 items-center gap-1.5'>
              <CopyButton
                value={cfg.subdomain_url}
                variant='outline'
                size='sm'
                tooltip={t('Copy portal URL')}
              >
                <span className='ml-1'>{t('Copy')}</span>
              </CopyButton>
              <Button
                variant='outline'
                size='sm'
                render={
                  <a
                    href={cfg.subdomain_url}
                    target='_blank'
                    rel='noopener noreferrer'
                  />
                }
              >
                <ExternalLink className='size-3.5' aria-hidden='true' />
                {t('Open My Site')}
              </Button>
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader className='pb-2'>
            <CardTitle className='flex items-center gap-2 text-sm'>
              <ShieldCheck className='size-4' aria-hidden='true' />
              {t('Dedicated API Base URL')}
            </CardTitle>
            <CardDescription>
              {t('OpenAI-compatible API endpoint bound to your subdomain.')}
            </CardDescription>
          </CardHeader>
          <CardContent className='flex items-center justify-between gap-2'>
            <code className='bg-muted rounded px-2 py-1 text-sm break-all'>
              {cfg.api_base_url}
            </code>
            <CopyButton
              value={cfg.api_base_url}
              variant='outline'
              size='sm'
              tooltip={t('Copy API Base URL')}
            >
              <span className='ml-1'>{t('Copy')}</span>
            </CopyButton>
          </CardContent>
        </Card>
      </div>

      {/* Sticky action bar */}
      <div className='bg-background/95 border-border sticky top-0 z-20 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-2.5 shadow-xs backdrop-blur-xs'>
        <div className='flex items-center gap-2'>
          <span className='text-sm font-medium'>
            {t('Portal Branding & Appearance')}
          </span>
          {hasUnsavedChanges && (
            <Badge variant='secondary' className='text-xs'>
              {t('Unsaved changes')}
            </Badge>
          )}
        </div>
        <div className='flex items-center gap-2'>
          <Button
            type='button'
            size='sm'
            variant='outline'
            disabled={props.readOnly || resetPortalMutation.isPending}
            onClick={() => setResetDialogOpen(true)}
          >
            <RotateCcw className='size-3.5' aria-hidden='true' />
            {t('Reset Appearance')}
          </Button>
          <Button
            type='button'
            size='sm'
            disabled={props.readOnly || saveMutation.isPending}
            onClick={() => saveMutation.mutate()}
          >
            <Save className='size-3.5' aria-hidden='true' />
            {saveMutation.isPending ? t('Saving...') : t('Save Changes')}
          </Button>
        </div>
      </div>

      {/* Two-column layout: 4 config groups on the left, sticky isolated preview on the right */}
      <div className='grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_380px]'>
        <div className='space-y-4'>
          {/* Group 1: Basic Brand Identity & Access Policy */}
          <Card>
            <CardHeader>
              <CardTitle className='text-base'>
                {t('Brand Identity & Access Policy')}
              </CardTitle>
              <CardDescription>
                {t(
                  'Subdomain prefix changes are managed by platform administrators.'
                )}
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-4'>
              <div className='grid gap-4 sm:grid-cols-2'>
                <div className='space-y-1.5'>
                  <Label htmlFor='site-brand-name'>{t('Brand Name')}</Label>
                  <Input
                    id='site-brand-name'
                    disabled={props.readOnly}
                    aria-invalid={Boolean(brandConflictError)}
                    value={brandName}
                    onChange={(e) => {
                      setBrandConflictError(null)
                      setDraft((prev) => ({
                        ...prev,
                        brandName: e.target.value,
                      }))
                    }}
                    placeholder={t('Shown as site title on your subdomain')}
                  />
                  {brandConflictError && (
                    <p className='text-destructive text-xs'>
                      {brandConflictError}
                    </p>
                  )}
                </div>

                <div className='space-y-1.5'>
                  <Label htmlFor='site-contact-info'>{t('Contact Info')}</Label>
                  <Input
                    id='site-contact-info'
                    disabled={props.readOnly}
                    value={contactInfo}
                    onChange={(e) =>
                      setDraft((prev) => ({
                        ...prev,
                        contactInfo: e.target.value,
                      }))
                    }
                    placeholder={t(
                      'WeChat / Telegram / Email shown on customer wallet page for top-ups'
                    )}
                  />
                </div>

                <div className='space-y-1.5 sm:col-span-2'>
                  <Label htmlFor='site-logo-url'>{t('Logo URL (HTTPS)')}</Label>
                  <Input
                    id='site-logo-url'
                    disabled={props.readOnly}
                    value={logoUrl}
                    onChange={(e) =>
                      setDraft((prev) => ({ ...prev, logoUrl: e.target.value }))
                    }
                    placeholder='https://example.com/logo.png'
                  />
                  {logoUrl.trim() && !validateHttpsPortalUrl(logoUrl) && (
                    <p className='text-destructive text-xs'>
                      {t('Logo URL must be a valid HTTPS URL')}
                    </p>
                  )}
                </div>

                <div className='flex items-center justify-between rounded-lg border px-3 py-2.5 sm:col-span-2'>
                  <div>
                    <Label htmlFor='site-self-register'>
                      {t('Allow Self-Registration')}
                    </Label>
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Customers signing up on your subdomain are automatically bound to you.'
                      )}
                    </p>
                  </div>
                  <Switch
                    id='site-self-register'
                    disabled={props.readOnly}
                    checked={allowSelfRegister}
                    onCheckedChange={(checked) =>
                      setDraft((prev) => ({
                        ...prev,
                        allowSelfRegister: checked,
                      }))
                    }
                  />
                </div>

                <div className='flex items-start justify-between gap-4 rounded-lg border px-3 py-2.5 sm:col-span-2'>
                  <div className='space-y-1'>
                    <Label htmlFor='site-allow-oauth-login'>
                      {t('Allow Third-Party Login (e.g. Google)')}
                    </Label>
                    <p className='text-muted-foreground text-xs leading-relaxed'>
                      {t(
                        'Allow customers on your subdomain to sign in, register, and link accounts with configured OAuth providers such as Google. Note: the provider consent screen displays the unified platform OAuth app name, while accounts, pricing, and branding remain isolated to your subdomain.'
                      )}
                    </p>
                    {cfg.agent_oauth_enabled === false && (
                      <p className='text-xs text-amber-600 dark:text-amber-400'>
                        {t(
                          'Third-party login on agent subdomains is currently disabled by the platform administrator.'
                        )}
                      </p>
                    )}
                  </div>
                  <Switch
                    id='site-allow-oauth-login'
                    disabled={props.readOnly}
                    checked={portalConfig.allow_oauth_login !== false}
                    onCheckedChange={(checked) =>
                      updatePortal((prev) => ({
                        ...prev,
                        allow_oauth_login: checked,
                      }))
                    }
                  />
                </div>

                <div className='space-y-1.5'>
                  <Label>{t('Default Registration Template')}</Label>
                  <Select
                    disabled={props.readOnly}
                    value={defaultTemplateId}
                    items={templateItems}
                    onValueChange={(v) => {
                      if (v) {
                        setDraft((prev) => ({ ...prev, defaultTemplateId: v }))
                      }
                    }}
                  >
                    <SelectTrigger className='w-full'>
                      <SelectValue>
                        {templateItems[defaultTemplateId] ??
                          t('None (Default Markup)')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='0'>
                        {t('None (Default Markup)')}
                      </SelectItem>
                      {templates.map((tpl) => {
                        const displayName = formatTemplateDisplayName(
                          tpl.name,
                          t
                        )
                        return (
                          <SelectItem key={tpl.id} value={String(tpl.id)}>
                            {displayName}
                            {tpl.is_default ? ` (${t('Default')})` : ''}
                          </SelectItem>
                        )
                      })}
                    </SelectContent>
                  </Select>
                </div>

                <div className='space-y-1.5'>
                  <Label htmlFor='site-welcome-quota'>
                    {t('Registration Welcome Bonus (USD)')}
                  </Label>
                  <Input
                    id='site-welcome-quota'
                    type='number'
                    min='0'
                    step='0.01'
                    disabled={props.readOnly}
                    value={welcomeQuotaUsd}
                    onChange={(e) =>
                      setDraft((prev) => ({
                        ...prev,
                        welcomeQuotaUsd: e.target.value,
                      }))
                    }
                  />
                  {parsedWelcomeQuota < 0 ? (
                    <p className='text-destructive text-xs'>
                      {t('Welcome quota must be non-negative')}
                    </p>
                  ) : (
                    <p className='text-muted-foreground text-xs tabular-nums'>
                      {t(
                        'Immediately transferred from your wallet when a customer self-registers'
                      )}
                      : {formatQuotaWithCurrency(parsedWelcomeQuota, { locale })}{' '}
                      ({formatNumber(parsedWelcomeQuota, locale)} {t('Quota')})
                    </p>
                  )}
                </div>
              </div>

              <Collapsible
                open={advancedBrandOpen}
                onOpenChange={setAdvancedBrandOpen}
              >
                <CollapsibleTrigger
                  render={
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      className='w-full justify-between'
                    />
                  }
                >
                  <span>
                    {t('Advanced Brand & Technical Settings')}
                  </span>
                  {advancedBrandOpen ? (
                    <ChevronUp className='size-4' aria-hidden='true' />
                  ) : (
                    <ChevronDown className='size-4' aria-hidden='true' />
                  )}
                </CollapsibleTrigger>
                <CollapsibleContent className='mt-3 grid gap-4 rounded-lg border p-3 sm:grid-cols-2'>
                  <div className='space-y-1.5'>
                    <Label htmlFor='site-title-suffix'>
                      {t('Site Title Suffix')}
                    </Label>
                    <Input
                      id='site-title-suffix'
                      maxLength={60}
                      disabled={props.readOnly}
                      value={portalConfig.branding.site_title_suffix}
                      onChange={(e) =>
                        updatePortal((prev) => ({
                          ...prev,
                          branding: {
                            ...prev.branding,
                            site_title_suffix: e.target.value,
                          },
                        }))
                      }
                      placeholder={t('e.g. AI Creative Studio')}
                    />
                  </div>

                  <div className='space-y-1.5'>
                    <Label htmlFor='site-favicon-url'>
                      {t('Favicon URL (HTTPS)')}
                    </Label>
                    <Input
                      id='site-favicon-url'
                      disabled={props.readOnly}
                      value={portalConfig.branding.favicon_url}
                      onChange={(e) =>
                        updatePortal((prev) => ({
                          ...prev,
                          branding: {
                            ...prev.branding,
                            favicon_url: e.target.value,
                          },
                        }))
                      }
                      placeholder='https://example.com/favicon.png'
                    />
                    {portalConfig.branding.favicon_url.trim() &&
                      !validateHttpsPortalUrl(
                        portalConfig.branding.favicon_url
                      ) && (
                        <p className='text-destructive text-xs'>
                          {t('Favicon URL must be a valid HTTPS URL')}
                        </p>
                      )}
                  </div>

                  <div className='space-y-1.5 sm:col-span-2'>
                    <Label htmlFor='site-docs-url'>
                      {t('Documentation URL (HTTPS)')}
                    </Label>
                    <Input
                      id='site-docs-url'
                      disabled={props.readOnly}
                      value={portalConfig.branding.docs_url}
                      onChange={(e) =>
                        updatePortal((prev) => ({
                          ...prev,
                          branding: {
                            ...prev.branding,
                            docs_url: e.target.value,
                          },
                        }))
                      }
                      placeholder='https://docs.example.com'
                    />
                    {portalConfig.branding.docs_url.trim() &&
                      !validateHttpsPortalUrl(
                        portalConfig.branding.docs_url
                      ) && (
                        <p className='text-destructive text-xs'>
                          {t('Documentation URL must be a valid HTTPS URL')}
                        </p>
                      )}
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Leave empty to hide the Docs button on your subdomain.'
                      )}
                    </p>
                  </div>

                  <div className='space-y-1.5 sm:col-span-2'>
                    <Label htmlFor='site-footer-html'>{t('Footer HTML')}</Label>
                    <Textarea
                      id='site-footer-html'
                      rows={3}
                      disabled={props.readOnly}
                      value={footerHtml}
                      onChange={(e) =>
                        setDraft((prev) => ({
                          ...prev,
                          footerHtml: e.target.value,
                        }))
                      }
                      placeholder={t(
                        'Plain text or safe links (e.g. <a href="https://example.com">Support</a>)'
                      )}
                    />
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Only plain text, basic emphasis, and https/mailto links are permitted; scripts and embeds are removed automatically.'
                      )}
                    </p>
                    {footerHtml.trim() && (
                      <div className='bg-muted/30 rounded-md border p-3'>
                        <div className='text-muted-foreground mb-1 text-[11px] font-medium uppercase'>
                          {t('Sanitized Preview')}
                        </div>
                        <AgentSafeFooter html={footerHtml} />
                      </div>
                    )}
                  </div>

                  <div className='flex items-center justify-between rounded-lg border px-3 py-2.5 sm:col-span-2'>
                    <div>
                      <Label htmlFor='site-host-isolation'>
                        {t('Enforce API Host Isolation')}
                      </Label>
                      <p className='text-muted-foreground text-xs'>
                        {t(
                          'Reject customer API key calls sent to the primary platform domain.'
                        )}
                      </p>
                    </div>
                    <Switch
                      id='site-host-isolation'
                      disabled={props.readOnly}
                      checked={enforceApiHostIsolation}
                      onCheckedChange={(checked) =>
                        setDraft((prev) => ({
                          ...prev,
                          enforceApiHostIsolation: checked,
                        }))
                      }
                    />
                  </div>
                </CollapsibleContent>
              </Collapsible>
            </CardContent>
          </Card>

          {/* Group 2: Theme & Visual Style */}
          <Card>
            <CardHeader>
              <CardTitle className='flex items-center gap-2 text-base'>
                <Palette className='size-4' aria-hidden='true' />
                {t('Theme & Visual Style')}
              </CardTitle>
              <CardDescription>
                {t(
                  'Sets the default visual baseline for your subdomain. Customers can still adjust light/dark mode in their own browser.'
                )}
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-5'>
              <div className='space-y-2'>
                <Label>{t('Color preset')}</Label>
                <div className='grid grid-cols-2 gap-2.5 sm:grid-cols-5'>
                  {THEME_PRESETS.map((preset) => {
                    const selected =
                      portalConfig.theme.preset === preset.value
                    return (
                      <button
                        key={preset.value}
                        type='button'
                        disabled={props.readOnly}
                        onClick={() =>
                          updatePortal((prev) => ({
                            ...prev,
                            theme: { ...prev.theme, preset: preset.value },
                          }))
                        }
                        className={cn(
                          'border-border flex flex-col items-stretch rounded-lg border p-1.5 text-left transition',
                          selected
                            ? 'ring-primary border-primary ring-2'
                            : 'hover:border-primary/50'
                        )}
                      >
                        <div
                          className='relative h-9 rounded-md'
                          style={{
                            background:
                              preset.value === 'default'
                                ? 'linear-gradient(135deg, oklch(0.68 0.2 25) 0%, oklch(0.8 0.17 85) 25%, oklch(0.72 0.18 155) 50%, oklch(0.66 0.19 245) 75%, oklch(0.68 0.2 315) 100%)'
                                : `linear-gradient(135deg, ${preset.swatches[0]} 0%, ${preset.swatches[1] ?? preset.swatches[0]} 100%)`,
                          }}
                        >
                          {selected && (
                            <span className='bg-primary text-primary-foreground absolute top-1 right-1 flex size-4 items-center justify-center rounded-full'>
                              <Check className='size-2.5' aria-hidden='true' />
                            </span>
                          )}
                        </div>
                        <span className='mt-1.5 truncate text-center text-xs'>
                          {t(`preset.${preset.value}`)}
                        </span>
                      </button>
                    )
                  })}
                </div>
              </div>

              <div className='grid gap-4 sm:grid-cols-3'>
                <div className='space-y-1.5'>
                  <Label htmlFor='portal-primary-color'>
                    {t('Custom Primary Color (Hex)')}
                  </Label>
                  <div className='flex items-center gap-2'>
                    <input
                      type='color'
                      aria-label={t('Pick primary color')}
                      disabled={props.readOnly}
                      value={isValidHexColor(primaryHex) ? primaryHex : '#2563eb'}
                      onChange={(e) =>
                        updatePortal((prev) => ({
                          ...prev,
                          theme: {
                            ...prev.theme,
                            primary_color: e.target.value.toLowerCase(),
                          },
                        }))
                      }
                      className='border-input bg-background h-9 w-10 shrink-0 cursor-pointer rounded-md border p-1'
                    />
                    <Input
                      id='portal-primary-color'
                      disabled={props.readOnly}
                      value={portalConfig.theme.primary_color}
                      onChange={(e) =>
                        updatePortal((prev) => ({
                          ...prev,
                          theme: {
                            ...prev.theme,
                            primary_color: e.target.value,
                          },
                        }))
                      }
                      placeholder='#2563eb'
                      className='font-mono text-xs'
                    />
                    {primaryHex && (
                      <Button
                        type='button'
                        size='sm'
                        variant='ghost'
                        disabled={props.readOnly}
                        onClick={() =>
                          updatePortal((prev) => ({
                            ...prev,
                            theme: { ...prev.theme, primary_color: '' },
                          }))
                        }
                      >
                        {t('Clear')}
                      </Button>
                    )}
                  </div>
                  {!primaryHexValid && (
                    <p className='text-destructive text-xs'>
                      {t('Primary color must be a valid 6-digit hex color')}
                    </p>
                  )}
                  {primaryHexValid && contrastInfo && (
                    <div className='flex items-center gap-1.5 text-xs'>
                      <Badge
                        variant='outline'
                        className='font-mono text-[11px]'
                        style={{
                          backgroundColor: primaryHex,
                          color: contrastInfo.fg,
                          borderColor: primaryHex,
                        }}
                      >
                        AA {contrastInfo.ratio}:1
                      </Badge>
                      <span className='text-muted-foreground'>
                        {t('Auto-balanced foreground')}
                      </span>
                    </div>
                  )}
                  {primaryHexValid && !contrastInfo && (
                    <p className='text-muted-foreground text-xs'>
                      {t('Leave empty to use the preset primary color.')}
                    </p>
                  )}
                </div>

                <div className='space-y-1.5'>
                  <Label>{t('Default Color Mode')}</Label>
                  <Select
                    disabled={props.readOnly}
                    value={portalConfig.theme.default_color_mode}
                    items={colorModeItems}
                    onValueChange={(v) => {
                      if (!v) return
                      updatePortal((prev) => ({
                        ...prev,
                        theme: {
                          ...prev.theme,
                          default_color_mode: v as AgentPortalColorMode,
                        },
                      }))
                    }}
                  >
                    <SelectTrigger className='w-full'>
                      <SelectValue>
                        {colorModeItems[portalConfig.theme.default_color_mode] ??
                          t('System')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='system'>{t('System')}</SelectItem>
                      <SelectItem value='light'>{t('Light')}</SelectItem>
                      <SelectItem value='dark'>{t('Dark')}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <div className='space-y-1.5'>
                  <Label>{t('Border radius')}</Label>
                  <Select
                    disabled={props.readOnly}
                    value={portalConfig.theme.radius}
                    items={radiusItems}
                    onValueChange={(v) => {
                      if (!v) return
                      updatePortal((prev) => ({
                        ...prev,
                        theme: { ...prev.theme, radius: v },
                      }))
                    }}
                  >
                    <SelectTrigger className='w-full'>
                      <SelectValue>
                        {radiusItems[portalConfig.theme.radius] ??
                          t('System default')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      {RADIUS_OPTIONS.map((opt) => (
                        <SelectItem key={opt.value} value={opt.value}>
                          {opt.value === 'default'
                            ? t('System default')
                            : opt.labelKey}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>
            </CardContent>
          </Card>

          {/* Group 3: Portal Home, Login & Notices */}
          <Card>
            <CardHeader>
              <CardTitle className='flex items-center gap-2 text-base'>
                <LayoutTemplate className='size-4' aria-hidden='true' />
                {t('Home Page, Login & Notices')}
              </CardTitle>
              <CardDescription>
                {t(
                  'Customize landing content, login welcome copy, and subdomain-only announcements without leaking primary platform content.'
                )}
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-4'>
              <div className='grid gap-4 sm:grid-cols-2'>
                <div className='space-y-1.5 sm:col-span-2'>
                  <Label>{t('Home Page Mode')}</Label>
                  <Select
                    disabled={props.readOnly}
                    value={portalConfig.content.home_mode}
                    items={homeModeItems}
                    onValueChange={(v) => {
                      if (!v) return
                      updatePortal((prev) => ({
                        ...prev,
                        content: {
                          ...prev.content,
                          home_mode: v as AgentPortalHomeMode,
                        },
                      }))
                    }}
                  >
                    <SelectTrigger className='w-full'>
                      <SelectValue>
                        {homeModeItems[portalConfig.content.home_mode] ??
                          t('Default Branded Landing Page')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='default_branded'>
                        {t('Default Branded Landing Page')}
                      </SelectItem>
                      <SelectItem value='structured'>
                        {t('Structured Agent Portal Home')}
                      </SelectItem>
                      <SelectItem value='redirect_login'>
                        {t('Redirect Visitors Directly to Sign-In')}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <div className='space-y-1.5'>
                  <Label htmlFor='portal-login-headline'>
                    {t('Login Headline')}
                  </Label>
                  <Input
                    id='portal-login-headline'
                    maxLength={80}
                    disabled={props.readOnly}
                    value={portalConfig.branding.login_headline}
                    onChange={(e) =>
                      updatePortal((prev) => ({
                        ...prev,
                        branding: {
                          ...prev.branding,
                          login_headline: e.target.value,
                        },
                      }))
                    }
                    placeholder={t('Welcome to our AI creative API platform')}
                  />
                </div>

                <div className='space-y-1.5'>
                  <Label htmlFor='portal-login-subtitle'>
                    {t('Login Subtitle')}
                  </Label>
                  <Input
                    id='portal-login-subtitle'
                    maxLength={200}
                    disabled={props.readOnly}
                    value={portalConfig.branding.login_subtitle}
                    onChange={(e) =>
                      updatePortal((prev) => ({
                        ...prev,
                        branding: {
                          ...prev.branding,
                          login_subtitle: e.target.value,
                        },
                      }))
                    }
                    placeholder={t(
                      'OpenAI-compatible image and chat models with pay-as-you-go billing'
                    )}
                  />
                </div>

                {portalConfig.content.home_mode !== 'redirect_login' && (
                  <>
                    <div className='space-y-1.5'>
                      <Label htmlFor='portal-hero-badge'>
                        {t('Hero Badge')}
                      </Label>
                      <Input
                        id='portal-hero-badge'
                        maxLength={40}
                        disabled={props.readOnly}
                        value={portalConfig.content.hero_badge}
                        onChange={(e) =>
                          updatePortal((prev) => ({
                            ...prev,
                            content: {
                              ...prev.content,
                              hero_badge: e.target.value,
                            },
                          }))
                        }
                        placeholder={t('e.g. Fast Image Generation Route')}
                      />
                    </div>

                    <div className='space-y-1.5'>
                      <Label htmlFor='portal-hero-title'>
                        {t('Hero Title')}
                      </Label>
                      <Input
                        id='portal-hero-title'
                        maxLength={80}
                        disabled={props.readOnly}
                        value={portalConfig.content.hero_title}
                        onChange={(e) =>
                          updatePortal((prev) => ({
                            ...prev,
                            content: {
                              ...prev.content,
                              hero_title: e.target.value,
                            },
                          }))
                        }
                        placeholder={t('Custom headline for your home page')}
                      />
                    </div>

                    <div className='space-y-1.5 sm:col-span-2'>
                      <Label htmlFor='portal-hero-subtitle'>
                        {t('Hero Subtitle')}
                      </Label>
                      <Textarea
                        id='portal-hero-subtitle'
                        rows={2}
                        maxLength={240}
                        disabled={props.readOnly}
                        value={portalConfig.content.hero_subtitle}
                        onChange={(e) =>
                          updatePortal((prev) => ({
                            ...prev,
                            content: {
                              ...prev.content,
                              hero_subtitle: e.target.value,
                            },
                          }))
                        }
                        placeholder={t(
                          'Short description of your AI API services'
                        )}
                      />
                    </div>
                  </>
                )}
              </div>

              {/* Highlights (up to 4) */}
              {portalConfig.content.home_mode === 'structured' && (
                <div className='space-y-2.5 rounded-lg border p-3'>
                  <div className='flex items-center justify-between'>
                    <div>
                      <Label>{t('Feature Highlights')}</Label>
                      <p className='text-muted-foreground text-xs'>
                        {t('Add up to 4 short highlight cards for your home page.')}
                      </p>
                    </div>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={
                        props.readOnly ||
                        portalConfig.content.highlights.length >= 4
                      }
                      onClick={() =>
                        updatePortal((prev) => ({
                          ...prev,
                          content: {
                            ...prev.content,
                            highlights: [
                              ...prev.content.highlights,
                              { title: '', description: '' },
                            ],
                          },
                        }))
                      }
                    >
                      <Plus className='size-3.5' aria-hidden='true' />
                      {t('Add Highlight')}
                    </Button>
                  </div>

                  {portalConfig.content.highlights.map((item, idx) => (
                    <div
                      key={HIGHLIGHT_SLOT_KEYS[idx] ?? item.title}
                      className='grid gap-2 rounded-md border p-2.5 sm:grid-cols-[1fr_1.5fr_auto]'
                    >
                      <Input
                        maxLength={40}
                        disabled={props.readOnly}
                        value={item.title}
                        onChange={(e) =>
                          updatePortal((prev) => ({
                            ...prev,
                            content: {
                              ...prev.content,
                              highlights: prev.content.highlights.map((h, i) =>
                                i === idx ? { ...h, title: e.target.value } : h
                              ),
                            },
                          }))
                        }
                        placeholder={t('Title')}
                      />
                      <Input
                        maxLength={120}
                        disabled={props.readOnly}
                        value={item.description}
                        onChange={(e) =>
                          updatePortal((prev) => ({
                            ...prev,
                            content: {
                              ...prev.content,
                              highlights: prev.content.highlights.map((h, i) =>
                                i === idx
                                  ? { ...h, description: e.target.value }
                                  : h
                              ),
                            },
                          }))
                        }
                        placeholder={t('Description')}
                      />
                      <Button
                        type='button'
                        size='icon'
                        variant='ghost'
                        aria-label={t('Remove highlight')}
                        disabled={props.readOnly}
                        onClick={() =>
                          updatePortal((prev) => ({
                            ...prev,
                            content: {
                              ...prev.content,
                              highlights: prev.content.highlights.filter(
                                (_, i) => i !== idx
                              ),
                            },
                          }))
                        }
                      >
                        <Trash2 className='size-4' aria-hidden='true' />
                      </Button>
                    </div>
                  ))}
                </div>
              )}

              {/* Notice Markdown */}
              <div className='space-y-1.5'>
                <Label htmlFor='portal-notice-md'>
                  {t('Subdomain Notice (Markdown)')}
                </Label>
                <Tabs defaultValue='edit'>
                  <TabsList className='h-8'>
                    <TabsTrigger value='edit' className='text-xs'>
                      {t('Edit')}
                    </TabsTrigger>
                    <TabsTrigger value='preview' className='text-xs'>
                      {t('Preview')}
                    </TabsTrigger>
                  </TabsList>
                  <TabsContent value='edit' className='mt-2'>
                    <Textarea
                      id='portal-notice-md'
                      rows={4}
                      maxLength={2000}
                      disabled={props.readOnly}
                      value={portalConfig.content.notice_markdown}
                      onChange={(e) =>
                        updatePortal((prev) => ({
                          ...prev,
                          content: {
                            ...prev.content,
                            notice_markdown: e.target.value,
                          },
                        }))
                      }
                      placeholder={t(
                        'Shown in the top notification center on your subdomain. Raw HTML is stripped automatically.'
                      )}
                    />
                  </TabsContent>
                  <TabsContent value='preview' className='mt-2'>
                    <div className='bg-muted/30 min-h-24 rounded-md border p-3'>
                      {portalConfig.content.notice_markdown.trim() ? (
                        <AgentSafeMarkdown
                          breaks
                          content={portalConfig.content.notice_markdown}
                        />
                      ) : (
                        <p className='text-muted-foreground text-xs'>
                          {t('No announcements at this time')}
                        </p>
                      )}
                    </div>
                  </TabsContent>
                </Tabs>
              </div>

              {/* About Markdown */}
              <div className='space-y-1.5'>
                <Label htmlFor='portal-about-md'>
                  {t('About Page Content (Markdown)')}
                </Label>
                <Tabs defaultValue='edit'>
                  <TabsList className='h-8'>
                    <TabsTrigger value='edit' className='text-xs'>
                      {t('Edit')}
                    </TabsTrigger>
                    <TabsTrigger value='preview' className='text-xs'>
                      {t('Preview')}
                    </TabsTrigger>
                  </TabsList>
                  <TabsContent value='edit' className='mt-2'>
                    <Textarea
                      id='portal-about-md'
                      rows={4}
                      maxLength={3000}
                      disabled={props.readOnly}
                      value={portalConfig.content.about_text}
                      onChange={(e) =>
                        updatePortal((prev) => ({
                          ...prev,
                          content: {
                            ...prev.content,
                            about_text: e.target.value,
                          },
                        }))
                      }
                      placeholder={t(
                        'Shown on the /about page of your subdomain. Raw HTML is stripped automatically.'
                      )}
                    />
                  </TabsContent>
                  <TabsContent value='preview' className='mt-2'>
                    <div className='bg-muted/30 min-h-24 rounded-md border p-3'>
                      {portalConfig.content.about_text.trim() ? (
                        <AgentSafeMarkdown
                          content={portalConfig.content.about_text}
                        />
                      ) : (
                        <p className='text-muted-foreground text-xs'>
                          {t('No about content has been configured yet.')}
                        </p>
                      )}
                    </div>
                  </TabsContent>
                </Tabs>
              </div>
            </CardContent>
          </Card>

          {/* Group 4: Navigation & API Guide Preferences (Collapsible advanced section) */}
          <Card>
            <Collapsible
              open={advancedNavOpen}
              onOpenChange={setAdvancedNavOpen}
            >
              <CardHeader className='flex flex-row items-center justify-between gap-2'>
                <div>
                  <CardTitle className='flex items-center gap-2 text-base'>
                    <Compass className='size-4' aria-hidden='true' />
                    {t('Navigation & API Guide')}
                  </CardTitle>
                  <CardDescription>
                    {t(
                      'Tailor top navigation, sidebar presets, and quick-start examples for your customers.'
                    )}
                  </CardDescription>
                </div>
                <CollapsibleTrigger
                  render={
                    <Button type='button' size='sm' variant='outline' />
                  }
                >
                  <span>
                    {advancedNavOpen ? t('Collapse') : t('Configure')}
                  </span>
                  {advancedNavOpen ? (
                    <ChevronUp className='size-3.5' aria-hidden='true' />
                  ) : (
                    <ChevronDown className='size-3.5' aria-hidden='true' />
                  )}
                </CollapsibleTrigger>
              </CardHeader>
              <CollapsibleContent>
                <CardContent className='space-y-5'>
              {/* Header nav switches */}
              <div className='space-y-2'>
                <Label>{t('Top Navigation Links')}</Label>
                <div className='grid gap-2.5 sm:grid-cols-2'>
                  {[
                    {
                      key: 'show_home' as const,
                      label: t('Show Home'),
                      checked:
                        portalConfig.navigation.show_home !== false &&
                        portalConfig.content.home_mode !== 'redirect_login',
                      disabled:
                        props.readOnly ||
                        portalConfig.content.home_mode === 'redirect_login',
                    },
                    {
                      key: 'show_pricing' as const,
                      label: t('Show Model Square / Pricing'),
                      checked: portalConfig.navigation.show_pricing !== false,
                      disabled: props.readOnly,
                    },
                    {
                      key: 'show_rankings' as const,
                      label: t('Show Rankings'),
                      checked: portalConfig.navigation.show_rankings === true,
                      disabled: props.readOnly,
                    },
                    {
                      key: 'show_docs' as const,
                      label: t('Show Docs (Requires Docs URL)'),
                      checked: portalConfig.navigation.show_docs !== false,
                      disabled: props.readOnly,
                    },
                    {
                      key: 'show_about' as const,
                      label: t('Show About'),
                      checked: portalConfig.navigation.show_about === true,
                      disabled: props.readOnly,
                    },
                  ].map((item) => (
                    <div
                      key={item.key}
                      className='flex items-center justify-between rounded-lg border px-3 py-2'
                    >
                      <Label
                        htmlFor={`nav-${item.key}`}
                        className='text-xs font-normal'
                      >
                        {item.label}
                      </Label>
                      <Switch
                        id={`nav-${item.key}`}
                        disabled={item.disabled}
                        checked={item.checked}
                        onCheckedChange={(checked) =>
                          updatePortal((prev) => ({
                            ...prev,
                            navigation: {
                              ...prev.navigation,
                              [item.key]: checked,
                            },
                          }))
                        }
                      />
                    </div>
                  ))}
                </div>
              </div>

              {/* Sidebar preset + optional hidden modules */}
              <div className='grid gap-4 sm:grid-cols-2'>
                <div className='space-y-1.5'>
                  <Label>{t('Sidebar Preset')}</Label>
                  <Select
                    disabled={props.readOnly}
                    value={portalConfig.navigation.sidebar_preset}
                    items={sidebarPresetItems}
                    onValueChange={(v) => {
                      if (!v) return
                      updatePortal((prev) => ({
                        ...prev,
                        navigation: {
                          ...prev.navigation,
                          sidebar_preset: v as AgentPortalSidebarPreset,
                        },
                      }))
                    }}
                  >
                    <SelectTrigger className='w-full'>
                      <SelectValue>
                        {sidebarPresetItems[
                          portalConfig.navigation.sidebar_preset
                        ] ?? t('Standard')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='standard'>{t('Standard')}</SelectItem>
                      <SelectItem value='image_focus'>
                        {t('Image Distribution Focus')}
                      </SelectItem>
                      <SelectItem value='minimal'>
                        {t('Minimal API Only')}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <div className='space-y-1.5'>
                  <Label>{t('Preferred API Scenario')}</Label>
                  <Select
                    disabled={props.readOnly}
                    value={portalConfig.api_guide.preferred_scenario}
                    items={scenarioItems}
                    onValueChange={(v) => {
                      if (!v) return
                      updatePortal((prev) => ({
                        ...prev,
                        api_guide: {
                          ...prev.api_guide,
                          preferred_scenario: v as AgentPortalScenario,
                        },
                      }))
                    }}
                  >
                    <SelectTrigger className='w-full'>
                      <SelectValue>
                        {scenarioItems[
                          portalConfig.api_guide.preferred_scenario
                        ] ?? t('General')}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value='general'>{t('General')}</SelectItem>
                      <SelectItem value='image'>
                        {t('Image Generation')}
                      </SelectItem>
                      <SelectItem value='chat'>{t('Chat')}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>

              <div className='space-y-2'>
                <Label>{t('Hide Optional Sidebar Modules')}</Label>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Core modules (Overview, API Keys, Usage Logs, Wallet, Profile, Security) are always kept visible.'
                  )}
                </p>
                <div className='flex flex-wrap gap-3 pt-1'>
                  {AGENT_PORTAL_OPTIONAL_SIDEBAR_MODULES.map((mod) => {
                    const hiddenByPreset = presetImpliedHidden.has(mod)
                    const checked =
                      hiddenByPreset ||
                      portalConfig.navigation.hidden_sidebar_modules.includes(
                        mod
                      )
                    return (
                      <label
                        key={mod}
                        className={cn(
                          'flex items-center gap-2 rounded-md border px-2.5 py-1.5 text-xs',
                          hiddenByPreset
                            ? 'bg-muted/50 text-muted-foreground cursor-not-allowed'
                            : 'cursor-pointer'
                        )}
                      >
                        <Checkbox
                          disabled={props.readOnly || hiddenByPreset}
                          checked={checked}
                          onCheckedChange={(val) =>
                            toggleHiddenModule(mod, Boolean(val))
                          }
                        />
                        <span>{t(OPTIONAL_MODULE_LABELS[mod])}</span>
                        {hiddenByPreset && (
                          <Badge
                            variant='secondary'
                            className='px-1.5 py-0 text-[10px]'
                          >
                            {t('Preset')}
                          </Badge>
                        )}
                      </label>
                    )
                  })}
                </div>
              </div>

              {/* API Guide fields */}
              <div className='grid gap-4 sm:grid-cols-2'>
                <div className='space-y-1.5'>
                  <Label htmlFor='portal-endpoint-label'>
                    {t('API Endpoint Label')}
                  </Label>
                  <Input
                    id='portal-endpoint-label'
                    maxLength={60}
                    disabled={props.readOnly}
                    value={portalConfig.api_guide.endpoint_label}
                    onChange={(e) =>
                      updatePortal((prev) => ({
                        ...prev,
                        api_guide: {
                          ...prev.api_guide,
                          endpoint_label: e.target.value,
                        },
                      }))
                    }
                    placeholder={t('Dedicated API Endpoint')}
                  />
                </div>

                <div className='space-y-1.5'>
                  <Label htmlFor='portal-recommended-model'>
                    {t('Recommended Model')}
                  </Label>
                  <Input
                    id='portal-recommended-model'
                    maxLength={100}
                    disabled={props.readOnly}
                    value={portalConfig.api_guide.recommended_model}
                    onChange={(e) =>
                      updatePortal((prev) => ({
                        ...prev,
                        api_guide: {
                          ...prev.api_guide,
                          recommended_model: e.target.value,
                        },
                      }))
                    }
                    placeholder='gpt-image-1'
                    className='font-mono text-xs'
                  />
                  {!recommendedModelValid && (
                    <p className='text-destructive text-xs'>
                      {t('Invalid recommended model name')}
                    </p>
                  )}
                </div>

                <div className='space-y-1.5 sm:col-span-2'>
                  <Label htmlFor='portal-endpoint-desc'>
                    {t('API Endpoint Description')}
                  </Label>
                  <Input
                    id='portal-endpoint-desc'
                    maxLength={160}
                    disabled={props.readOnly}
                    value={portalConfig.api_guide.endpoint_description}
                    onChange={(e) =>
                      updatePortal((prev) => ({
                        ...prev,
                        api_guide: {
                          ...prev.api_guide,
                          endpoint_description: e.target.value,
                        },
                      }))
                    }
                    placeholder={t(
                      'Optimized for ComfyUI, Cherry Studio, and OpenAI SDK clients'
                    )}
                  />
                </div>
              </div>
            </CardContent>
              </CollapsibleContent>
            </Collapsible>
          </Card>
        </div>

        {/* Right sticky live preview column */}
        <div className='lg:sticky lg:top-20'>
          <AgentPortalPreviewCard
            brandName={brandName}
            logoUrl={logoUrl}
            footerHtml={footerHtml}
            subdomainUrl={cfg.subdomain_url}
            apiBaseUrl={cfg.api_base_url}
            portalConfig={portalConfig}
          />
        </div>
      </div>

      <ConfirmDialog
        open={resetDialogOpen}
        onOpenChange={setResetDialogOpen}
        title={t('Reset portal appearance to default?')}
        desc={t(
          'This resets theme, custom primary color, home page layout, notices, and navigation preferences back to system defaults. Your brand name, logo, domain, and registration policy will be preserved.'
        )}
        confirmText={t('Reset Appearance')}
        destructive
        isLoading={resetPortalMutation.isPending}
        handleConfirm={() => resetPortalMutation.mutate()}
      />
    </div>
  )
}
