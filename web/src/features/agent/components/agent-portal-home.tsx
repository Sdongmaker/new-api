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
import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowRight, BookOpen, ImageIcon, Sparkles, Terminal } from 'lucide-react'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { PublicLayout } from '@/components/layout'
import { Footer } from '@/components/layout/components/footer'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { CTA, Features, Hero, HowItWorks, Stats } from '@/features/home/components'
import { useStatus } from '@/hooks/use-status'
import { parseHeaderNavModulesFromStatus } from '@/lib/nav-modules'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import type { AgentSiteInfo } from '../types'

interface AgentPortalHomeProps {
  agentSite: AgentSiteInfo
}

function escapePosixSingleQuoted(value: string): string {
  return value.replaceAll("'", "'\\''")
}

function buildQuickStartSnippet(
  apiBaseUrl: string,
  scenario: 'general' | 'image' | 'chat',
  recommendedModel: string
): { endpoint: string; curl: string } {
  const isImage = scenario === 'image'
  const model = recommendedModel || (isImage ? 'gpt-image-1' : 'your-model')
  const endpoint = isImage
    ? `${apiBaseUrl}/images/generations`
    : `${apiBaseUrl}/chat/completions`
  const payload = isImage
    ? {
        model,
        prompt: 'A serene minimalist studio desk in morning light',
        size: '1024x1024',
      }
    : {
        model,
        messages: [{ role: 'user', content: 'Hello!' }],
      }

  const safeEndpoint = `'${escapePosixSingleQuoted(endpoint)}'`
  const formattedJson = JSON.stringify(payload, null, 2)
    .split('\n')
    .map((line, idx) => (idx === 0 ? line : `  ${line}`))
    .join('\n')
  const safeBody = `'${escapePosixSingleQuoted(formattedJson)}'`

  const curl = [
    `curl -X POST ${safeEndpoint} \\`,
    `  -H "Authorization: Bearer sk-your-api-key" \\`,
    `  -H "Content-Type: application/json" \\`,
    `  -d ${safeBody}`,
  ].join('\n')
  return { endpoint, curl }
}

export function AgentPortalHome(props: AgentPortalHomeProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { status } = useStatus()
  const isAuthenticated = useAuthStore((s) => Boolean(s.auth.user))
  const systemName = useSystemConfigStore((s) => s.config.systemName)

  const portal = props.agentSite.portal_config
  const homeMode = portal?.content?.home_mode ?? 'default_branded'

  useEffect(() => {
    if (homeMode !== 'redirect_login') return
    void navigate({
      to: isAuthenticated ? '/dashboard' : '/sign-in',
      replace: true,
    })
  }, [homeMode, isAuthenticated, navigate])

  if (homeMode === 'redirect_login') {
    return (
      <PublicLayout showMainContainer={false}>
        <main className='flex min-h-[60vh] items-center justify-center'>
          <div className='text-muted-foreground text-sm'>{t('Loading...')}</div>
        </main>
      </PublicLayout>
    )
  }

  if (homeMode === 'default_branded') {
    return (
      <PublicLayout showMainContainer={false}>
        <Hero isAuthenticated={isAuthenticated} />
        <Stats />
        <Features />
        <HowItWorks />
        <CTA isAuthenticated={isAuthenticated} />
        <Footer />
      </PublicLayout>
    )
  }

  const headerNav = parseHeaderNavModulesFromStatus(
    status as Record<string, unknown> | null
  )
  const brandName = props.agentSite.brand_name?.trim() || systemName
  const serverOrigin =
    (status?.server_address as string | undefined)?.replace(/\/+$/, '') ||
    (typeof window !== 'undefined' ? window.location.origin : '')
  const apiBaseUrl = `${serverOrigin}/v1`
  const docsUrl =
    headerNav.docs && portal?.navigation?.show_docs !== false
      ? portal?.branding?.docs_url?.trim() || ''
      : ''
  const showPricing =
    headerNav.pricing.enabled && portal?.navigation?.show_pricing !== false
  const allowSelfRegister =
    status?.register_enabled !== false && props.agentSite.allow_self_register
  const heroBadge = portal?.content?.hero_badge?.trim()
  const heroTitle =
    portal?.content?.hero_title?.trim() ||
    t('Dedicated AI API Portal for {{brand}}', { brand: brandName })
  const heroSubtitle =
    portal?.content?.hero_subtitle?.trim() ||
    t(
      'Unified OpenAI-compatible API endpoint with reliable routing, transparent usage logs, and dedicated support.'
    )
  const highlights = portal?.content?.highlights ?? []
  const scenario = portal?.api_guide?.preferred_scenario ?? 'general'
  const endpointLabel =
    portal?.api_guide?.endpoint_label?.trim() || t('Dedicated API Endpoint')
  const endpointDescription =
    portal?.api_guide?.endpoint_description?.trim() ||
    t('Use this endpoint in your SDK or client applications.')
  const snippet = buildQuickStartSnippet(
    apiBaseUrl,
    scenario,
    portal?.api_guide?.recommended_model?.trim() ?? ''
  )

  return (
    <PublicLayout showMainContainer={false}>
      <main className='relative overflow-hidden'>
        <section className='mx-auto max-w-6xl px-6 pt-20 pb-14 md:pt-28 md:pb-20'>
          <div className='grid gap-10 lg:grid-cols-12 lg:items-start'>
            <div className='min-w-0 max-w-full space-y-6 lg:col-span-6'>
              {heroBadge && (
                <Badge
                  variant='secondary'
                  className='bg-primary/10 text-primary border-primary/20 gap-1.5 rounded-full border px-3 py-1 text-xs font-medium'
                >
                  <Sparkles className='size-3.5' aria-hidden='true' />
                  {heroBadge}
                </Badge>
              )}

              <h1 className='text-foreground text-3xl font-bold tracking-tight sm:text-4xl lg:text-5xl'>
                {heroTitle}
              </h1>

              <p className='text-muted-foreground max-w-xl text-base leading-relaxed'>
                {heroSubtitle}
              </p>

              <div className='flex flex-wrap items-center gap-3 pt-2'>
                {isAuthenticated ? (
                  <Button
                    className='h-11 px-5'
                    render={<Link to='/dashboard' />}
                  >
                    {t('Go to Dashboard')}
                    <ArrowRight className='ml-1.5 size-4' aria-hidden='true' />
                  </Button>
                ) : (
                  <>
                    <Button
                      className='h-11 px-5'
                      render={
                        <Link to={allowSelfRegister ? '/sign-up' : '/sign-in'} />
                      }
                    >
                      {allowSelfRegister ? t('Get Started') : t('Sign in')}
                      <ArrowRight className='ml-1.5 size-4' aria-hidden='true' />
                    </Button>
                    {allowSelfRegister && (
                      <Button
                        variant='outline'
                        className='h-11 px-5'
                        render={<Link to='/sign-in' />}
                      >
                        {t('Sign in')}
                      </Button>
                    )}
                  </>
                )}
                {showPricing && (
                  <Button
                    variant='outline'
                    className='h-11 px-5'
                    render={<Link to='/pricing' />}
                  >
                    {t('View Pricing')}
                  </Button>
                )}
                {docsUrl && (
                  <Button
                    variant='outline'
                    className='h-11 gap-1.5 px-5'
                    render={
                      <a
                        href={docsUrl}
                        target='_blank'
                        rel='noopener noreferrer'
                      />
                    }
                  >
                    <BookOpen className='size-4' aria-hidden='true' />
                    {t('Docs')}
                  </Button>
                )}
              </div>
            </div>

            <div className='min-w-0 max-w-full lg:col-span-6'>
              <Card className='min-w-0 max-w-full overflow-hidden shadow-sm'>
                <CardHeader className='pb-3'>
                  <div className='flex flex-wrap items-center justify-between gap-2'>
                    <CardTitle className='flex min-w-0 items-center gap-2 text-base'>
                      {scenario === 'image' ? (
                        <ImageIcon
                          className='text-primary size-4 shrink-0'
                          aria-hidden='true'
                        />
                      ) : (
                        <Terminal
                          className='text-primary size-4 shrink-0'
                          aria-hidden='true'
                        />
                      )}
                      <span className='break-words'>{endpointLabel}</span>
                    </CardTitle>
                    <Badge
                      variant='outline'
                      className='shrink-0 font-mono text-[11px]'
                    >
                      {scenario === 'image' ? t('Image API') : t('OpenAI API')}
                    </Badge>
                  </div>
                  <CardDescription>{endpointDescription}</CardDescription>
                </CardHeader>
                <CardContent className='min-w-0 max-w-full space-y-4'>
                  <div className='bg-muted/60 flex min-w-0 max-w-full items-center justify-between gap-2 rounded-lg border px-3 py-2'>
                    <code className='min-w-0 flex-1 truncate font-mono text-xs sm:text-sm'>
                      {apiBaseUrl}
                    </code>
                    <CopyButton
                      value={apiBaseUrl}
                      variant='ghost'
                      size='sm'
                      className='shrink-0'
                      tooltip={t('Copy API Base URL')}
                    />
                  </div>

                  <div className='min-w-0 max-w-full space-y-1.5'>
                    <div className='flex flex-wrap items-center justify-between gap-2'>
                      <span className='text-muted-foreground text-xs font-medium'>
                        {t('Quick Start Example')}
                      </span>
                      <CopyButton
                        value={snippet.curl}
                        variant='ghost'
                        size='sm'
                        className='shrink-0'
                        tooltip={t('Copy')}
                      />
                    </div>
                    <pre className='bg-muted/40 text-foreground max-w-full overflow-x-auto rounded-lg border p-3 font-mono text-xs leading-relaxed'>
                      <code>{snippet.curl}</code>
                    </pre>
                  </div>
                </CardContent>
              </Card>
            </div>
          </div>

          {highlights.length > 0 && (
            <div className='mt-14 grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
              {highlights.map((item) => (
                <Card
                  key={`${item.title}::${item.description}`}
                  size='sm'
                >
                  <CardHeader>
                    <CardTitle className='text-sm font-semibold'>
                      {item.title}
                    </CardTitle>
                  </CardHeader>
                  <CardContent>
                    <p className='text-muted-foreground text-xs leading-relaxed'>
                      {item.description}
                    </p>
                  </CardContent>
                </Card>
              ))}
            </div>
          )}
        </section>
      </main>
      <Footer />
    </PublicLayout>
  )
}
