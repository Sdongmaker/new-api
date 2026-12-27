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
import { Globe, Moon, Sun } from 'lucide-react'
import { useMemo, useState, type CSSProperties } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useTheme } from '@/context/theme-provider'
import { cn } from '@/lib/utils'

import {
  buildPrimaryColorVariables,
  PRESET_LIGHT_PREVIEW_TOKENS,
  validateHttpsPortalUrl,
} from '../lib/portal-theme'
import type { AgentPortalConfig } from '../types'
import { AgentSafeFooter } from './agent-safe-footer'

interface AgentPortalPreviewCardProps {
  brandName: string
  logoUrl: string
  footerHtml: string
  subdomainUrl: string
  apiBaseUrl: string
  portalConfig: AgentPortalConfig
}

type PreviewView = 'login' | 'home' | 'console'

// Explicit light/dark surface tokens keep the preview isolated even when the
// outer admin console is in the opposite color mode.
const LIGHT_SURFACE_VARS: Record<string, string> = {
  '--background': 'oklch(1 0 0)',
  '--foreground': 'oklch(0.145 0 0)',
  '--card': 'oklch(1 0 0)',
  '--card-foreground': 'oklch(0.145 0 0)',
  '--muted': 'oklch(0.97 0 0)',
  '--muted-foreground': 'oklch(0.49 0 0)',
  '--border': 'oklch(0.93 0 0)',
  '--input': 'oklch(0.93 0 0)',
  '--primary': 'oklch(0.692 0.141 243.716)',
  '--primary-foreground': 'oklch(1 0 0)',
}

const DARK_SURFACE_VARS: Record<string, string> = {
  '--background': 'oklch(0.235 0 0)',
  '--foreground': 'oklch(0.965 0 0)',
  '--card': 'oklch(0.285 0 0)',
  '--card-foreground': 'oklch(0.965 0 0)',
  '--muted': 'oklch(0.305 0 0)',
  '--muted-foreground': 'oklch(0.78 0 0)',
  '--border': 'oklch(1 0 0 / 10%)',
  '--input': 'oklch(1 0 0 / 17%)',
  '--primary': 'oklch(0.54 0.142 248.516)',
  '--primary-foreground': 'oklch(1 0 0)',
}

export function AgentPortalPreviewCard(props: AgentPortalPreviewCardProps) {
  const { t } = useTranslation()
  const { resolvedTheme } = useTheme()
  const hostIsDark = resolvedTheme === 'dark'
  const [view, setView] = useState<PreviewView>('home')
  const [previewDark, setPreviewDark] = useState(
    () => props.portalConfig.theme.default_color_mode === 'dark'
  )
  const [failedFaviconUrl, setFailedFaviconUrl] = useState<string | null>(null)

  const portal = props.portalConfig
  const displayBrand = props.brandName.trim() || t('Agent Portal')
  const titleSuffix = portal.branding.site_title_suffix.trim()
  const tabTitle = titleSuffix ? `${displayBrand} - ${titleSuffix}` : displayBrand

  const candidateFavicon =
    (portal.branding.favicon_url.trim() &&
    validateHttpsPortalUrl(portal.branding.favicon_url)
      ? portal.branding.favicon_url.trim()
      : '') ||
    (props.logoUrl.trim() && validateHttpsPortalUrl(props.logoUrl)
      ? props.logoUrl.trim()
      : '')

  // Inheritable baseline surface variables sit on the outer wrapper so
  // `[data-theme-preset='...']` CSS rules on the inner canvas always take effect
  // without being overridden by inline styles on the same element.
  const outerSurfaceStyle = useMemo<CSSProperties>(
    () => (previewDark ? DARK_SURFACE_VARS : LIGHT_SURFACE_VARS) as CSSProperties,
    [previewDark]
  )

  // Only needed when previewing Light mode while the outer host console is Dark,
  // because `<html class="dark">` would otherwise match `.dark [data-theme-preset]`.
  const lightInDarkOverrideStyle = useMemo<CSSProperties | undefined>(() => {
    if (!hostIsDark || previewDark) return undefined
    const tokens = PRESET_LIGHT_PREVIEW_TOKENS[portal.theme.preset]
    if (!tokens) return undefined
    return {
      ...LIGHT_SURFACE_VARS,
      ...tokens,
    } as CSSProperties
  }, [hostIsDark, portal.theme.preset, previewDark])

  // Apply custom hex `--primary*` inline ONLY when primary_color is non-empty.
  const customPrimaryStyle = useMemo<CSSProperties | undefined>(() => {
    const primaryVars = buildPrimaryColorVariables(
      portal.theme.primary_color,
      previewDark
    )
    return primaryVars ? (primaryVars as CSSProperties) : undefined
  }, [portal.theme.primary_color, previewDark])

  const effectiveHidden = useMemo(() => {
    const set = new Set<string>(portal.navigation.hidden_sidebar_modules)
    if (portal.navigation.sidebar_preset === 'image_focus') {
      set.add('chat')
    } else if (portal.navigation.sidebar_preset === 'minimal') {
      set.add('playground')
      set.add('chat')
      set.add('audit')
      set.add('midjourney')
      set.add('task')
    }
    return set
  }, [
    portal.navigation.hidden_sidebar_modules,
    portal.navigation.sidebar_preset,
  ])

  const presetAttr =
    portal.theme.preset !== 'default' ? portal.theme.preset : undefined
  const radiusAttr =
    portal.theme.radius !== 'default' ? portal.theme.radius : undefined

  return (
    <Card className='overflow-hidden'>
      <CardHeader className='pb-3'>
        <div className='flex items-center justify-between gap-2'>
          <div>
            <CardTitle className='text-sm'>{t('Live Preview')}</CardTitle>
            <CardDescription className='text-xs'>
              {t('Scoped preview — does not alter your current console theme.')}
            </CardDescription>
          </div>
          <Button
            type='button'
            size='sm'
            variant='outline'
            aria-label={
              previewDark
                ? t('Switch preview to light mode')
                : t('Switch preview to dark mode')
            }
            onClick={() => setPreviewDark((prev) => !prev)}
          >
            {previewDark ? (
              <Sun className='size-3.5' aria-hidden='true' />
            ) : (
              <Moon className='size-3.5' aria-hidden='true' />
            )}
            <span className='ml-1 text-xs'>
              {previewDark ? t('Dark') : t('Light')}
            </span>
          </Button>
        </div>

        <Tabs
          value={view}
          onValueChange={(v) => setView(v as PreviewView)}
          className='pt-1'
        >
          <TabsList className='grid w-full grid-cols-3'>
            <TabsTrigger value='login' className='text-xs'>
              {t('Login')}
            </TabsTrigger>
            <TabsTrigger value='home' className='text-xs'>
              {t('Home')}
            </TabsTrigger>
            <TabsTrigger value='console' className='text-xs'>
              {t('Console')}
            </TabsTrigger>
          </TabsList>
        </Tabs>
      </CardHeader>

      <CardContent className='pt-0'>
        <div className='border-border overflow-hidden rounded-lg border shadow-xs'>
          {/* Simulated browser tab & address bar */}
          <div className='bg-muted/70 border-border flex flex-col gap-1.5 border-b px-2.5 py-2'>
            <div className='flex items-center gap-1.5'>
              <span className='bg-destructive/60 size-2 rounded-full' />
              <span className='bg-warning/60 size-2 rounded-full' />
              <span className='bg-success/60 size-2 rounded-full' />
              <div className='bg-background border-border/70 ml-1 flex min-w-0 flex-1 items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px]'>
                {candidateFavicon && failedFaviconUrl !== candidateFavicon ? (
                  <img
                    key={candidateFavicon}
                    src={candidateFavicon}
                    alt=''
                    referrerPolicy='no-referrer'
                    className='size-3.5 shrink-0 rounded-xs object-contain'
                    onError={() => setFailedFaviconUrl(candidateFavicon)}
                  />
                ) : (
                  <Globe
                    className='text-muted-foreground size-3 shrink-0'
                    aria-hidden='true'
                  />
                )}
                <span className='truncate font-medium'>{tabTitle}</span>
              </div>
            </div>
            <div className='text-muted-foreground truncate px-1 font-mono text-[10px]'>
              {props.subdomainUrl || 'https://agent.example.com'}
            </div>
          </div>

          {/* Isolated preview canvas: outer holds baseline surface vars, preset div lets CSS rules apply, inner applies optional custom primary_color */}
          <div
            className={previewDark ? 'dark' : undefined}
            style={outerSurfaceStyle}
          >
            <div
              data-slot='agent-portal-preview-canvas'
              data-theme-preset={presetAttr}
              data-theme-radius={radiusAttr}
              style={lightInDarkOverrideStyle}
              className='bg-background text-foreground min-h-[290px] transition-colors'
            >
              <div
                data-slot='agent-portal-preview-primary-scope'
                style={customPrimaryStyle}
                className='p-4 text-xs'
              >
              {view === 'login' && (
                <div className='mx-auto flex max-w-[260px] flex-col gap-3 py-2'>
                  <div className='flex items-center justify-center gap-2'>
                    {props.logoUrl.trim() &&
                    validateHttpsPortalUrl(props.logoUrl) ? (
                      <img
                        src={props.logoUrl.trim()}
                        alt={displayBrand}
                        referrerPolicy='no-referrer'
                        className='size-6 rounded object-contain'
                      />
                    ) : null}
                    <span className='text-sm font-semibold'>{displayBrand}</span>
                  </div>

                  {(portal.branding.login_headline.trim() ||
                    portal.branding.login_subtitle.trim()) && (
                    <div
                      className='bg-muted/60 border-border space-y-0.5 border px-2.5 py-2 text-center'
                      style={{ borderRadius: 'var(--radius)' }}
                    >
                      {portal.branding.login_headline.trim() && (
                        <div className='font-semibold'>
                          {portal.branding.login_headline.trim()}
                        </div>
                      )}
                      {portal.branding.login_subtitle.trim() && (
                        <div className='text-muted-foreground text-[11px]'>
                          {portal.branding.login_subtitle.trim()}
                        </div>
                      )}
                    </div>
                  )}

                  <div
                    className='bg-card border-border space-y-2 border p-3'
                    style={{ borderRadius: 'var(--radius)' }}
                  >
                    <div className='bg-muted h-7 rounded border' />
                    <div className='bg-muted h-7 rounded border' />
                    <div
                      className='bg-primary text-primary-foreground flex h-7 items-center justify-center font-medium'
                      style={{ borderRadius: 'calc(var(--radius) * 0.7)' }}
                    >
                      {t('Sign in')}
                    </div>
                  </div>

                  {props.footerHtml.trim() && (
                    <div className='pt-1 text-center text-[10px]'>
                      <AgentSafeFooter
                        html={props.footerHtml}
                        className='text-[10px]'
                      />
                    </div>
                  )}
                </div>
              )}

              {view === 'home' && (
                <div className='space-y-3'>
                  <div className='border-border flex items-center justify-between border-b pb-2'>
                    <span className='font-semibold'>{displayBrand}</span>
                    <div className='text-muted-foreground flex items-center gap-2 text-[10px]'>
                      {portal.navigation.show_home !== false &&
                        portal.content.home_mode !== 'redirect_login' && (
                          <span>{t('Home')}</span>
                        )}
                      {portal.navigation.show_pricing !== false && (
                        <span>{t('Pricing')}</span>
                      )}
                      {portal.navigation.show_rankings === true && (
                        <span>{t('Rankings')}</span>
                      )}
                      {portal.navigation.show_docs !== false &&
                        portal.branding.docs_url.trim() && (
                          <span>{t('Docs')}</span>
                        )}
                      {portal.navigation.show_about === true && (
                        <span>{t('About')}</span>
                      )}
                    </div>
                  </div>

                  {portal.content.home_mode === 'redirect_login' ? (
                    <div
                      className='bg-muted/50 border-border space-y-1.5 border p-4 text-center'
                      style={{ borderRadius: 'var(--radius)' }}
                    >
                      <Badge variant='secondary' className='text-[10px]'>
                        {t('Redirect to Login')}
                      </Badge>
                      <p className='text-muted-foreground text-[11px]'>
                        {t(
                          'Unauthenticated visitors opening "/" are redirected straight to the sign-in page.'
                        )}
                      </p>
                    </div>
                  ) : (
                    <>
                      <div className='space-y-1.5'>
                        {portal.content.hero_badge.trim() && (
                          <span
                            className='bg-primary/15 text-primary inline-block px-2 py-0.5 text-[10px] font-medium'
                            style={{ borderRadius: '9999px' }}
                          >
                            {portal.content.hero_badge.trim()}
                          </span>
                        )}
                        <h4 className='text-sm leading-snug font-bold'>
                          {portal.content.hero_title.trim() ||
                            t('Dedicated AI API Portal for {{brand}}', {
                              brand: displayBrand,
                            })}
                        </h4>
                        <p className='text-muted-foreground line-clamp-2 text-[11px]'>
                          {portal.content.hero_subtitle.trim() ||
                            t(
                              'Unified OpenAI-compatible API endpoint with reliable routing, transparent usage logs, and dedicated support.'
                            )}
                        </p>
                        <div className='flex gap-2 pt-1'>
                          <span
                            className='bg-primary text-primary-foreground px-2.5 py-1 text-[11px] font-medium'
                            style={{
                              borderRadius: 'calc(var(--radius) * 0.7)',
                            }}
                          >
                            {t('Get Started')}
                          </span>
                          <span
                            className='border-border border px-2.5 py-1 text-[11px]'
                            style={{
                              borderRadius: 'calc(var(--radius) * 0.7)',
                            }}
                          >
                            {t('View Pricing')}
                          </span>
                        </div>
                      </div>

                      {portal.content.highlights.length > 0 && (
                        <div className='grid grid-cols-2 gap-1.5'>
                          {portal.content.highlights.slice(0, 4).map((h) => (
                            <div
                              key={`${h.title}::${h.description}`}
                              className='bg-card border-border border p-2'
                              style={{
                                borderRadius: 'calc(var(--radius) * 0.75)',
                              }}
                            >
                              <div className='truncate text-[11px] font-medium'>
                                {h.title || t('Highlight')}
                              </div>
                              <div className='text-muted-foreground line-clamp-1 text-[10px]'>
                                {h.description}
                              </div>
                            </div>
                          ))}
                        </div>
                      )}

                      <div
                        className='bg-muted/50 border-border border p-2 font-mono text-[10px]'
                        style={{ borderRadius: 'calc(var(--radius) * 0.75)' }}
                      >
                        <div className='text-muted-foreground mb-0.5 truncate'>
                          {portal.api_guide.endpoint_label.trim() ||
                            t('Dedicated API Endpoint')}
                        </div>
                        <div className='truncate'>
                          {props.apiBaseUrl || 'https://agent.example.com/v1'}
                          {portal.api_guide.preferred_scenario === 'image'
                            ? '/images/generations'
                            : '/chat/completions'}
                        </div>
                      </div>
                    </>
                  )}
                </div>
              )}

              {view === 'console' && (
                <div className='grid grid-cols-[96px_minmax(0,1fr)] gap-2.5'>
                  <div
                    className='bg-muted/50 border-border space-y-1 border p-2 text-[10px]'
                    style={{ borderRadius: 'calc(var(--radius) * 0.75)' }}
                  >
                    <div className='truncate pb-1 font-semibold'>
                      {displayBrand}
                    </div>
                    <div
                      className='bg-primary text-primary-foreground px-1.5 py-1 font-medium'
                      style={{ borderRadius: 'calc(var(--radius) * 0.5)' }}
                    >
                      {t('Overview')}
                    </div>
                    <div className='px-1.5 py-0.5'>{t('API Keys')}</div>
                    <div className='px-1.5 py-0.5'>{t('Logs')}</div>
                    {!effectiveHidden.has('playground') && (
                      <div className='text-muted-foreground px-1.5 py-0.5'>
                        {t('Playground')}
                      </div>
                    )}
                    {!effectiveHidden.has('chat') && (
                      <div className='text-muted-foreground px-1.5 py-0.5'>
                        {t('Chat')}
                      </div>
                    )}
                    {!effectiveHidden.has('midjourney') && (
                      <div className='text-muted-foreground px-1.5 py-0.5'>
                        {t('Drawing')}
                      </div>
                    )}
                    {!effectiveHidden.has('task') && (
                      <div className='text-muted-foreground px-1.5 py-0.5'>
                        {t('Tasks')}
                      </div>
                    )}
                    {!effectiveHidden.has('audit') && (
                      <div className='text-muted-foreground px-1.5 py-0.5'>
                        {t('Audit')}
                      </div>
                    )}
                    <div className='px-1.5 py-0.5'>{t('Wallet')}</div>
                  </div>

                  <div className='space-y-2'>
                    <div
                      className='bg-card border-border border p-2.5'
                      style={{ borderRadius: 'calc(var(--radius) * 0.75)' }}
                    >
                      <div className='font-medium'>
                        {portal.api_guide.endpoint_label.trim() ||
                          t('Dedicated API Endpoint')}
                      </div>
                      <div className='text-muted-foreground mt-0.5 truncate font-mono text-[10px]'>
                        {props.apiBaseUrl || 'https://agent.example.com/v1'}
                      </div>
                    </div>
                    <div
                      className='bg-card border-border space-y-1 border p-2.5'
                      style={{ borderRadius: 'calc(var(--radius) * 0.75)' }}
                    >
                      <div className='text-muted-foreground text-[10px]'>
                        {t('Recommended Model')}
                      </div>
                      <div className='font-mono text-[11px] font-medium'>
                        {portal.api_guide.recommended_model.trim() ||
                          (portal.api_guide.preferred_scenario === 'image'
                            ? 'gpt-image-1'
                            : 'gpt-4o-mini')}
                      </div>
                    </div>
                    <div className='flex items-center gap-1.5'>
                      <span
                        className={cn(
                          'bg-primary text-primary-foreground px-2 py-1 text-[10px] font-medium'
                        )}
                        style={{ borderRadius: 'calc(var(--radius) * 0.6)' }}
                      >
                        {t('Create API Key')}
                      </span>
                    </div>
                  </div>
                </div>
              )}
              </div>
            </div>
          </div>
        </div>
      </CardContent>
    </Card>
  )
}
