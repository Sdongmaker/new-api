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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import {
  ThemeCustomizationProvider,
  useThemeCustomization,
} from '@/context/theme-customization-provider'
import { ThemeProvider, useTheme } from '@/context/theme-provider'
import * as aboutApi from '@/features/about/api'
import { About } from '@/features/about/index'
import { Hero } from '@/features/home/components/sections/hero'
import { Home } from '@/features/home/index'
import { DEFAULT_LOGO } from '@/lib/constants'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useSystemConfigStore } from '@/stores/system-config-store'

import * as agentApi from '../api'
import { AgentAuthBrandingBanner } from '../components/agent-auth-branding-banner'
import { AgentPortalHome } from '../components/agent-portal-home'
import { AgentPortalPreviewCard } from '../components/agent-portal-preview-card'
import { AgentSafeMarkdown } from '../components/agent-safe-markdown'
import { AgentSiteConfigTab } from '../console/site-config-tab'
import { AgentPortalThemeSync } from '../hooks/use-agent-portal-theme'
import {
  adjustPrimaryForDarkMode,
  buildPrimaryColorVariables,
  CONTROLLED_PORTAL_CSS_VARS,
  createDefaultAgentPortalConfig,
  getContrastRatio,
  getRelativeLuminance,
  pickContrastForeground,
  resolvePortalDocumentTitle,
  resolvePortalFavicon,
  validateHttpsPortalUrl,
} from '../lib/portal-theme'
import type { AgentSiteConfig, AgentSiteInfo } from '../types'

beforeEach(() => {
  localStorage.clear()
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  localStorage.clear()
  useSystemConfigStore.getState().setConfig({ agentSite: undefined })
  useSystemConfigStore.getState().setLoading(false)
  document.documentElement.classList.remove('light', 'dark')
  for (const attr of document.body.getAttributeNames()) {
    if (attr.startsWith('data-theme-')) document.body.removeAttribute(attr)
  }
  for (const v of CONTROLLED_PORTAL_CSS_VARS) {
    document.body.style.removeProperty(v)
  }
})

describe('portal-theme WCAG 2.1 contrast, dark-mode protection, and metadata resolution', () => {
  test('pickContrastForeground guarantees WCAG AA (>= 4.5:1) across representative colors', () => {
    const swatches = [
      '#000000',
      '#ffffff',
      '#2563eb',
      '#e11d48',
      '#facc15',
      '#10b981',
      '#7c3aed',
      '#0f172a',
      '#f97316',
      '#06b6d4',
      '#7a7a7a',
      '#767676',
    ]
    for (const hex of swatches) {
      const fg = pickContrastForeground(hex)
      const ratio = getContrastRatio(hex, fg)
      expect(ratio).toBeGreaterThanOrEqual(4.5)
    }
    expect(pickContrastForeground('#facc15')).toBe('#0f172a')
    expect(pickContrastForeground('#1d4ed8')).toBe('#ffffff')
    // Mid-gray crossover falls back to #000000 to guarantee >= 4.5:1 AA contrast.
    expect(pickContrastForeground('#7a7a7a')).toBe('#000000')
    expect(getContrastRatio('#7a7a7a', '#000000')).toBeGreaterThanOrEqual(4.5)
  })

  test('adjustPrimaryForDarkMode lightens ultra-dark colors while preserving readable ones', () => {
    const lifted = adjustPrimaryForDarkMode('#0b1020')
    expect(getRelativeLuminance(lifted)).toBeGreaterThanOrEqual(0.14)
    expect(adjustPrimaryForDarkMode('#e11d48')).toBe('#e11d48')
  })

  test('buildPrimaryColorVariables rejects non-hex and CSS injection strings', () => {
    expect(buildPrimaryColorVariables('', false)).toBeNull()
    expect(buildPrimaryColorVariables('red', false)).toBeNull()
    expect(
      buildPrimaryColorVariables('#ff0000;background:url(evil)', false)
    ).toBeNull()

    const vars = buildPrimaryColorVariables('#111827', true)
    expect(vars).not.toBeNull()
    if (vars) {
      expect(vars['--primary']).not.toBe('#111827')
      expect(
        getContrastRatio(vars['--primary'], vars['--primary-foreground'])
      ).toBeGreaterThanOrEqual(4.5)
    }
  })

  test('resolvePortalDocumentTitle and resolvePortalFavicon apply custom branding with safe fallbacks', () => {
    const portalCfg = {
      ...createDefaultAgentPortalConfig(),
      branding: {
        favicon_url: 'https://cdn.alice.example/fav.ico',
        site_title_suffix: 'Image API',
        login_headline: '',
        login_subtitle: '',
        docs_url: '',
      },
    }
    const site: AgentSiteInfo = {
      prefix: 'alice',
      brand_name: 'Alice Studio',
      logo_url: 'https://cdn.alice.example/logo.png',
      footer_html: '',
      contact_info: '',
      allow_self_register: true,
      enforce_api_host_isolation: false,
      portal_config: portalCfg,
    }

    expect(resolvePortalDocumentTitle('Primary', site)).toBe(
      'Alice Studio - Image API'
    )
    expect(resolvePortalFavicon('https://primary.example/logo.png', site)).toBe(
      'https://cdn.alice.example/fav.ico'
    )

    // Unsafe private-IP favicon falls back to logo_url.
    const unsafeFavSite: AgentSiteInfo = {
      ...site,
      portal_config: {
        ...portalCfg,
        branding: {
          ...portalCfg.branding,
          favicon_url: 'https://127.0.0.1/fav.ico',
          site_title_suffix: '',
        },
      },
    }
    expect(resolvePortalDocumentTitle('Primary', unsafeFavSite)).toBe(
      'Alice Studio'
    )
    expect(resolvePortalFavicon('', unsafeFavSite)).toBe(
      'https://cdn.alice.example/logo.png'
    )
    expect(resolvePortalFavicon('', undefined)).toBe(DEFAULT_LOGO)
  })

  test('validateHttpsPortalUrl blocks non-https, userinfo, private IPs, localhost, and control chars', () => {
    expect(validateHttpsPortalUrl('')).toBe(true)
    expect(validateHttpsPortalUrl('https://cdn.alice.example/logo.png')).toBe(
      true
    )
    expect(validateHttpsPortalUrl('http://cdn.alice.example/logo.png')).toBe(
      false
    )
    expect(validateHttpsPortalUrl('javascript:alert(1)')).toBe(false)
    expect(validateHttpsPortalUrl('https://user:pass@example.com/a.png')).toBe(
      false
    )
    expect(validateHttpsPortalUrl('https://127.0.0.1/a.png')).toBe(false)
    expect(validateHttpsPortalUrl('https://10.0.0.1/a.png')).toBe(false)
    expect(validateHttpsPortalUrl('https://169.254.169.254/meta')).toBe(false)
    expect(validateHttpsPortalUrl('https://[::1]/a.png')).toBe(false)
    expect(validateHttpsPortalUrl('https://localhost/a.png')).toBe(false)
    expect(
      validateHttpsPortalUrl(
        'https://metadata.google.internal/computeMetadata/v1/'
      )
    ).toBe(false)
    expect(
      validateHttpsPortalUrl('https://host.docker.internal/secret')
    ).toBe(false)
    expect(validateHttpsPortalUrl('https://db.localdomain/a')).toBe(false)
    expect(validateHttpsPortalUrl('https://router.home.arpa/a')).toBe(false)
    expect(validateHttpsPortalUrl('https://127.1/secret')).toBe(false)
    expect(validateHttpsPortalUrl('https://0177.0.0.1/secret')).toBe(false)
    expect(validateHttpsPortalUrl('https://0x7f.0.0.1/secret')).toBe(false)
    expect(validateHttpsPortalUrl('https://169.254.43518/meta')).toBe(false)
    expect(validateHttpsPortalUrl('https://[fe80::1%25en0.1]/secret')).toBe(
      false
    )
    expect(validateHttpsPortalUrl('https://..example.com/a')).toBe(false)
    expect(validateHttpsPortalUrl('https://.com/a')).toBe(false)
    expect(validateHttpsPortalUrl('https://example.com/a\nb')).toBe(false)
  })
})

describe('AgentSafeMarkdown XSS defense and AgentAuthBrandingBanner', () => {
  test('AgentSafeMarkdown strips script, style, iframe, svg, img, and javascript links while keeping safe markdown', () => {
    const hostileMarkdown = [
      '## Welcome',
      '',
      '<script>alert("xss")</script>',
      '<style>body{display:none}</style>',
      '<iframe src="https://evil.example"></iframe>',
      '<svg onload="alert(1)"><circle /></svg>',
      '<img src="https://evil.example/track.png" onerror="alert(2)" />',
      '',
      '![tracking](https://evil.example/pixel.png)',
      '[Bad](javascript:alert(3))',
      '[Safe Docs](https://docs.alice.example/start)',
      '[Support](mailto:help@alice.example)',
    ].join('\n')

    const { container } = render(<AgentSafeMarkdown content={hostileMarkdown} />)
    expect(container.querySelector('script')).toBeNull()
    expect(container.querySelector('style')).toBeNull()
    expect(container.querySelector('iframe')).toBeNull()
    expect(container.querySelector('svg')).toBeNull()
    expect(container.querySelector('img')).toBeNull()

    const badLink = [...container.querySelectorAll('a')].find(
      (a) => a.textContent === 'Bad'
    )
    expect(badLink?.getAttribute('href')).toBeFalsy()

    const safeLink = container.querySelector(
      'a[href="https://docs.alice.example/start"]'
    )
    expect(safeLink).not.toBeNull()
    expect(safeLink).toHaveAttribute('target', '_blank')
    expect(safeLink).toHaveAttribute('rel', 'noopener noreferrer')

    const mailLink = container.querySelector('a[href="mailto:help@alice.example"]')
    expect(mailLink).not.toBeNull()
  })

  test('AgentAuthBrandingBanner renders custom headline/subtitle only on agent subdomains', () => {
    const { container, rerender } = render(<AgentAuthBrandingBanner />)
    expect(container.firstChild).toBeNull()

    useSystemConfigStore.getState().setConfig({
      agentSite: {
        prefix: 'alice',
        brand_name: 'Alice Studio',
        logo_url: '',
        footer_html: '',
        contact_info: '',
        allow_self_register: true,
        enforce_api_host_isolation: false,
        portal_config: {
          ...createDefaultAgentPortalConfig(),
          branding: {
            favicon_url: '',
            site_title_suffix: '',
            login_headline: 'Welcome to Alice Studio',
            login_subtitle: 'Fast image generation API',
            docs_url: '',
          },
        },
      },
    })

    rerender(<AgentAuthBrandingBanner />)
    expect(screen.getByText('Welcome to Alice Studio')).toBeVisible()
    expect(screen.getByText('Fast image generation API')).toBeVisible()
  })
})

describe('Agent portal theme baseline, customer override, Reset, and zero-pollution cleanup', () => {
  function ThemeHarness() {
    const theme = useTheme()
    const custom = useThemeCustomization()
    return (
      <div>
        <output aria-label='Active mode'>{theme.theme}</output>
        <output aria-label='Active preset'>{custom.customization.preset}</output>
        <button type='button' onClick={() => theme.setTheme('light')}>
          Switch Light
        </button>
        <button
          type='button'
          onClick={() => {
            theme.resetTheme()
            custom.resetCustomization()
          }}
        >
          Reset All
        </button>
      </div>
    )
  }

  test('applies agent baseline, honors user override, resets to agent baseline, and cleans CSS vars on unmount', async () => {
    const user = userEvent.setup()
    useSystemConfigStore.getState().setConfig({
      agentSite: {
        prefix: 'alice',
        brand_name: 'Alice Studio',
        logo_url: '',
        footer_html: '',
        contact_info: '',
        allow_self_register: true,
        enforce_api_host_isolation: false,
        portal_config: {
          ...createDefaultAgentPortalConfig(),
          theme: {
            preset: 'rose-garden',
            primary_color: '#e11d48',
            default_color_mode: 'dark',
            radius: 'lg',
          },
        },
      },
    })

    const { unmount } = render(
      <ThemeProvider>
        <ThemeCustomizationProvider>
          <AgentPortalThemeSync />
          <ThemeHarness />
        </ThemeCustomizationProvider>
      </ThemeProvider>
    )

    expect(screen.getByLabelText('Active mode')).toHaveTextContent('dark')
    expect(screen.getByLabelText('Active preset')).toHaveTextContent(
      'rose-garden'
    )
    expect(document.body).toHaveAttribute('data-theme-preset', 'rose-garden')
    expect(document.body).toHaveAttribute('data-theme-radius', 'lg')
    expect(document.body.style.getPropertyValue('--primary')).toBe('#e11d48')

    // Customer switches to light mode — respected over agent dark baseline.
    await user.click(screen.getByRole('button', { name: 'Switch Light' }))
    expect(screen.getByLabelText('Active mode')).toHaveTextContent('light')

    // Customer clicks Reset — restores agent dark + rose-garden baseline (not primary default).
    await user.click(screen.getByRole('button', { name: 'Reset All' }))
    expect(screen.getByLabelText('Active mode')).toHaveTextContent('dark')
    expect(screen.getByLabelText('Active preset')).toHaveTextContent(
      'rose-garden'
    )

    // Unmounting clears all 6 controlled CSS variables with zero residue.
    unmount()
    for (const v of CONTROLLED_PORTAL_CSS_VARS) {
      expect(document.body.style.getPropertyValue(v)).toBe('')
    }
  })
})

describe('AgentSiteConfigTab form, isolated live preview, and reset confirmation', () => {
  test('edits portal config with isolated preview without mutating document.body.style and supports confirm reset', async () => {
    const user = userEvent.setup()
    const baseCfg: AgentSiteConfig = {
      agent_id: 1,
      code: 'AG-10001',
      status: 1,
      subdomain_prefix: 'alice',
      subdomain_url: 'https://alice.28.al',
      api_base_url: 'https://alice.28.al/v1',
      brand_name: 'Alice Studio',
      logo_url: 'https://cdn.alice.example/logo.png',
      footer_html: '',
      contact_info: 'support@alice.example',
      allow_self_register: 1,
      default_template_id: 0,
      register_welcome_quota: 0,
      enforce_api_host_isolation: 0,
      portal_config: createDefaultAgentPortalConfig(),
    }

    vi.spyOn(agentApi, 'getAgentSiteConfig').mockResolvedValue(baseCfg)
    vi.spyOn(agentApi, 'listAgentPricingTemplates').mockResolvedValue([])
    const updateSpy = vi
      .spyOn(agentApi, 'updateAgentSiteConfig')
      .mockResolvedValue(baseCfg)

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    render(
      <QueryClientProvider client={queryClient}>
        <AgentSiteConfigTab readOnly={false} />
      </QueryClientProvider>
    )

    const hexInput = await screen.findByLabelText('Custom Primary Color (Hex)')
    await user.type(hexInput, '#7c3aed')

    // Live preview reflects custom color + WCAG badge while outer document.body stays untouched.
    expect(screen.getByText(/AA \d+\.\d+:1/)).toBeVisible()
    expect(document.body.style.getPropertyValue('--primary')).toBe('')

    const saveButtons = screen.getAllByRole('button', { name: 'Save Changes' })
    await user.click(saveButtons[0])
    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(1))
    expect(updateSpy.mock.calls[0][0].portal_config?.theme.primary_color).toBe(
      '#7c3aed'
    )

    // Reset appearance opens ConfirmDialog and sends reset_portal_config: true.
    await user.click(screen.getByRole('button', { name: 'Reset Appearance' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toBeVisible()
    const confirmButtons = screen.getAllByRole('button', {
      name: 'Reset Appearance',
    })
    const confirmButton = confirmButtons.at(-1)
    expect(confirmButton).toBeDefined()
    if (confirmButton) {
      await user.click(confirmButton)
    }
    await waitFor(() => expect(updateSpy).toHaveBeenCalledTimes(2))
    expect(updateSpy.mock.calls[1][0]).toEqual({ reset_portal_config: true })
  })

  test('AgentPortalPreviewCard preserves preset styling without inline --primary when primary_color is empty and recovers failed favicon URL', () => {
    const portal = createDefaultAgentPortalConfig()
    portal.theme.preset = 'rose-garden'
    portal.branding.favicon_url = 'https://cdn.alice.example/broken.ico'

    const { container, rerender } = render(
      <ThemeProvider defaultTheme='light'>
        <AgentPortalPreviewCard
          brandName='Alice Studio'
          logoUrl=''
          footerHtml=''
          subdomainUrl='https://alice.28.al'
          apiBaseUrl='https://alice.28.al/v1'
          portalConfig={portal}
        />
      </ThemeProvider>
    )

    const canvas = container.querySelector<HTMLElement>(
      '[data-slot="agent-portal-preview-canvas"]'
    )
    const primaryScope = container.querySelector<HTMLElement>(
      '[data-slot="agent-portal-preview-primary-scope"]'
    )
    expect(canvas).toHaveAttribute('data-theme-preset', 'rose-garden')
    // Must NOT have inline --primary overriding [data-theme-preset='rose-garden']
    expect(canvas?.style.getPropertyValue('--primary')).toBe('')
    expect(primaryScope?.style.getPropertyValue('--primary')).toBe('')

    // Simulate broken favicon -> falls back, then correcting URL recovers <img> immediately.
    const brokenImg = container.querySelector('img')
    expect(brokenImg).not.toBeNull()
    if (brokenImg) {
      fireEvent.error(brokenImg)
    }
    expect(container.querySelector('img')).toBeNull()

    const fixedPortal = {
      ...portal,
      branding: {
        ...portal.branding,
        favicon_url: 'https://cdn.alice.example/good.ico',
      },
    }
    rerender(
      <ThemeProvider defaultTheme='light'>
        <AgentPortalPreviewCard
          brandName='Alice Studio'
          logoUrl=''
          footerHtml=''
          subdomainUrl='https://alice.28.al'
          apiBaseUrl='https://alice.28.al/v1'
          portalConfig={fixedPortal}
        />
      </ThemeProvider>
    )
    const recoveredImg = container.querySelector('img')
    expect(recoveredImg).toHaveAttribute(
      'src',
      'https://cdn.alice.example/good.ico'
    )
  })
})

describe('Cold-start guards and HeaderNavModules intersection on About, Home, and Hero', () => {
  function renderInRouter(
    Component: () => React.ReactElement,
    queryClient: QueryClient,
    initialPath = '/'
  ) {
    const router = createRouter({
      routeTree: createRootRoute({ component: Component }),
      history: createMemoryHistory({ initialEntries: [initialPath] }),
    })
    return render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
  }

  test('About waits for statusLoading before branching so an agent URL can never render an iframe on cold start', async () => {
    useSystemConfigStore.getState().setLoading(true)
    useSystemConfigStore.getState().setConfig({ agentSite: undefined })
    vi.spyOn(aboutApi, 'getAboutContent').mockResolvedValue({
      success: true,
      message: '',
      data: 'https://attacker.example/phish',
    })

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    const { container } = renderInRouter(About, queryClient, '/about')

    // Even after /api/about resolves, iframe MUST NOT render while statusLoading is true.
    await waitFor(() =>
      expect(aboutApi.getAboutContent).toHaveBeenCalledTimes(1)
    )
    expect(container.querySelector('iframe')).toBeNull()
    expect(screen.queryByText('No About Content Set')).toBeNull()
  })

  test('Home waits for statusLoading before rendering primary Hero on cold visit', async () => {
    useSystemConfigStore.getState().setLoading(true)
    useSystemConfigStore.getState().setConfig({ agentSite: undefined })

    const queryClient = new QueryClient({
      defaultOptions: { queries: { enabled: false, retry: false } },
    })
    queryClient.setQueryData(STATUS_QUERY_KEY, {})

    renderInRouter(Home, queryClient, '/')

    expect(await screen.findByText('Loading...')).toBeVisible()
    expect(screen.queryByText('Unified API Gateway for')).toBeNull()
  })

  test('AgentPortalHome and Hero enforce HeaderNavModules intersection for pricing/docs and allow_self_register', async () => {
    const portal = createDefaultAgentPortalConfig()
    portal.content.home_mode = 'structured'
    portal.branding.docs_url = 'https://docs.alice.example/guide'
    portal.navigation.show_docs = true
    portal.navigation.show_pricing = true

    const agentSite: AgentSiteInfo = {
      prefix: 'alice',
      brand_name: 'Alice Studio',
      logo_url: '',
      footer_html: '',
      contact_info: '',
      allow_self_register: false,
      enforce_api_host_isolation: false,
      portal_config: portal,
    }
    useSystemConfigStore.getState().setLoading(false)
    useSystemConfigStore.getState().setConfig({ agentSite })

    const queryClient = new QueryClient({
      defaultOptions: { queries: { enabled: false, retry: false } },
    })
    // Backend HeaderNavModules disables both pricing and docs globally.
    queryClient.setQueryData(STATUS_QUERY_KEY, {
      server_address: 'https://alice.28.al',
      docs_link: 'https://docs.alice.example/guide',
      HeaderNavModules: JSON.stringify({
        home: true,
        console: true,
        pricing: { enabled: false, requireAuth: false },
        rankings: { enabled: false, requireAuth: false },
        docs: false,
        about: false,
      }),
    })

    const { unmount } = renderInRouter(
      () => <AgentPortalHome agentSite={agentSite} />,
      queryClient,
      '/'
    )

    const signInCtas = await screen.findAllByRole('button', { name: 'Sign in' })
    expect(signInCtas.some((el) => el.getAttribute('href') === '/sign-in')).toBe(
      true
    )
    expect(screen.queryByText('View Pricing')).toBeNull()
    expect(screen.queryByText('Docs')).toBeNull()
    unmount()

    // Also verify default_branded Hero obeys HeaderNavModules + allow_self_register=false.
    renderInRouter(() => <Hero isAuthenticated={false} />, queryClient, '/')
    const heroSignIn = await screen.findByRole('button', { name: 'Sign in' })
    expect(heroSignIn).toHaveAttribute('href', '/sign-in')
    expect(screen.queryByText('View Pricing')).toBeNull()
    expect(screen.queryByText('Docs')).toBeNull()
  })
})
