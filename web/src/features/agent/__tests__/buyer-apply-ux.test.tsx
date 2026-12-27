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
import { act, cleanup, render, renderHook, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { toast } from 'sonner'
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  test,
  vi,
} from 'vitest'

import { PublicHeader } from '@/components/layout/components/public-header'
import { checkIsActive } from '@/components/layout/lib/url-utils'
import { NotificationPopover } from '@/components/notification-popover'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { SignUp } from '@/features/auth/sign-up'
import { OverviewDashboard } from '@/features/dashboard/components/overview/overview-dashboard'
import { ProfileHeader } from '@/features/profile/components/profile-header'
import { Wallet } from '@/features/wallet'
import * as walletApi from '@/features/wallet/api'
import { useSidebarData } from '@/hooks/use-sidebar-data'
import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'
import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import * as agentApi from '../api'
import { ApplyAgentCard } from '../application/apply-agent-card'
import { ApplyAgentDialog } from '../application/apply-agent-dialog'
import { AgentContactRechargeCard } from '../components/agent-contact-recharge-card'
import { AgentPortalHome } from '../components/agent-portal-home'
import { AGENT_QUERY_KEYS, AGENT_STATUS } from '../constants'
import { useAgentSelfApplyEnabled } from '../hooks/use-agent-self-apply-enabled'
import {
  normalizeSubdomainPrefixInput,
  resolveWalletPayableCurrencySymbol,
} from '../lib/helpers'
import {
  buildOverviewCurlCommand,
  buildSetupGuideBackdropCode,
  resolveOverviewRequestGuide,
} from '../lib/overview-guide'
import { createDefaultAgentPortalConfig } from '../lib/portal-theme'
import type { AgentSiteInfo } from '../types'

function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
}

async function renderInRouter(
  Component: () => React.ReactElement,
  queryClient: QueryClient,
  initialPath = '/'
) {
  const router = createRouter({
    routeTree: createRootRoute({ component: Component }),
    history: createMemoryHistory({ initialEntries: [initialPath] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

function makeImageAgentSite(overrides: Partial<AgentSiteInfo> = {}): AgentSiteInfo {
  const portal = createDefaultAgentPortalConfig()
  portal.content.home_mode = 'structured'
  portal.api_guide.preferred_scenario = 'image'
  portal.api_guide.recommended_model = 'dall-e-3'
  return {
    prefix: 'alice',
    brand_name: 'Alice Image Studio',
    logo_url: '',
    footer_html: '<p>Alice Footer</p>',
    contact_info: 'WeChat: alice_art_vip',
    allow_self_register: true,
    enforce_api_host_isolation: false,
    portal_config: portal,
    ...overrides,
  }
}

const getAnimationsDescriptor = Object.getOwnPropertyDescriptor(
  HTMLElement.prototype,
  'getAnimations'
)

beforeAll(() => {
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
})

beforeEach(() => {
  useSystemConfigStore.getState().setLoading(false)
})

afterAll(() => {
  if (getAnimationsDescriptor) {
    Object.defineProperty(
      HTMLElement.prototype,
      'getAnimations',
      getAnimationsDescriptor
    )
  } else {
    Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
  }
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  window.localStorage.clear()
  useAuthStore.getState().auth.reset()
  useSystemConfigStore.getState().setConfig({
    agentSite: undefined,
    footerHtml: undefined,
  })
  useSystemConfigStore.getState().setLoading(false)
})

describe('PR #7 buyer & self-apply UX regressions', () => {
  test('AgentPortalHome adds min-w-0 max-w-full overflow guards on both columns and preserves ProjectAttribution footer', async () => {
    const site = makeImageAgentSite()
    useSystemConfigStore.getState().setConfig({ agentSite: site })

    const qc = createQueryClient()
    qc.setQueryData(STATUS_QUERY_KEY, {
      server_address: 'https://alice.28.al',
    })

    const { container } = await renderInRouter(
      () => <AgentPortalHome agentSite={site} />,
      qc
    )

    const gridCols = container.querySelectorAll('.lg\\:col-span-6')
    expect(gridCols).toHaveLength(2)
    for (const col of gridCols) {
      expect(col).toHaveClass('min-w-0', 'max-w-full')
    }

    const pre = container.querySelector('pre')
    expect(pre).not.toBeNull()
    expect(pre).toHaveClass('overflow-x-auto', 'max-w-full')
    expect(pre?.textContent).toContain('/v1/images/generations')

    // Protected project attribution in Footer remains intact
    const attributionLink = container.querySelector(
      'footer a[href="https://github.com/QuantumNous/new-api"]'
    )
    expect(attributionLink).not.toBeNull()
  })

  test('ApplyAgentDialog strips https:// and .rootDomain suffix on paste and avoids triple-error spam', async () => {
    const user = userEvent.setup()
    const toastErrorSpy = vi.spyOn(toast, 'error')
    vi.spyOn(agentApi, 'checkAgentApplicationAvailability').mockResolvedValue({
      prefix: { available: true, reason: 'AVAILABLE' },
      name: { available: true, reason: 'AVAILABLE' },
      brand_name: { available: true, reason: 'AVAILABLE' },
    })
    const submitSpy = vi
      .spyOn(agentApi, 'submitAgentApplication')
      .mockRejectedValue(new Error('Prefix already taken'))

    const qc = createQueryClient()
    render(
      <QueryClientProvider client={qc}>
        <ApplyAgentDialog
          open
          onOpenChange={() => undefined}
          rootDomain='28.al'
          reservedPrefixes={['admin', 'new']}
        />
      </QueryClientProvider>
    )

    // Client validation failure renders inline field errors only (no alert banner, no Sonner toast)
    await user.click(screen.getByRole('button', { name: 'Submit Application' }))
    expect(screen.getByText('Desired agent name is required')).toBeVisible()
    expect(screen.getByText('Subdomain prefix is required')).toBeVisible()
    expect(screen.getByText('Contact info is required')).toBeVisible()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(toastErrorSpy).not.toHaveBeenCalled()
    expect(submitSpy).not.toHaveBeenCalled()

    // Pasting full URL strips https:// and .28.al cleanly without doubling .28.al.28.al
    const prefixInput = screen.getByLabelText('Desired Subdomain Prefix')
    await user.type(prefixInput, 'https://alice.28.al')
    expect(prefixInput).toHaveValue('alice')
    expect(
      screen.getByText(
        'Automatically extracted the subdomain prefix from your input.'
      )
    ).toBeVisible()
    expect(screen.getByText('https://alice.28.al')).toBeVisible()
    expect(screen.queryByText(/alice\.28\.al\.28\.al/)).toBeNull()

    // Server error renders a single alert banner with zero duplicate Sonner toast
    await user.type(screen.getByLabelText('Agent Name'), 'Alice Studio')
    await user.type(
      screen.getByLabelText('Contact Information'),
      'wechat:alice'
    )
    await user.click(screen.getByRole('button', { name: 'Submit Application' }))

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Prefix already taken')
    expect(toastErrorSpy).not.toHaveBeenCalled()
  })

  test('normalizeSubdomainPrefixInput strips scheme, port, query, hash, and root domain suffix cleanly', () => {
    expect(normalizeSubdomainPrefixInput('https://alice.28.al', '28.al')).toEqual(
      { value: 'alice', stripped: true }
    )
    expect(normalizeSubdomainPrefixInput('ALICE.28.AL/login', '28.al')).toEqual({
      value: 'alice',
      stripped: true,
    })
    expect(normalizeSubdomainPrefixInput('alice.28.al:8443', '28.al')).toEqual({
      value: 'alice',
      stripped: true,
    })
    expect(
      normalizeSubdomainPrefixInput('alice.28.al:8443/sign-in', '28.al')
    ).toEqual({
      value: 'alice',
      stripped: true,
    })
    expect(
      normalizeSubdomainPrefixInput('https://alice.28.al?from=home', '28.al')
    ).toEqual({
      value: 'alice',
      stripped: true,
    })
    expect(
      normalizeSubdomainPrefixInput('https://alice.28.al#apply', '28.al')
    ).toEqual({
      value: 'alice',
      stripped: true,
    })
    expect(normalizeSubdomainPrefixInput('sub.alice.28.al', '28.al')).toEqual({
      value: 'sub.alice',
      stripped: true,
    })
    expect(normalizeSubdomainPrefixInput('alice.com', '28.al')).toEqual({
      value: 'alice.com',
      stripped: false,
    })
    expect(normalizeSubdomainPrefixInput('  MyShop  ', '28.al')).toEqual({
      value: 'myshop',
      stripped: false,
    })
  })

  test('discoverability shortcuts expose Become an Agent for eligible direct users and Agent badge + console link for active agents', async () => {
    const user = userEvent.setup()
    const qc = createQueryClient()
    qc.setQueryData(STATUS_QUERY_KEY, {})
    qc.setQueryData(AGENT_QUERY_KEYS.applicationEligibility, {
      enabled: true,
      eligible: true,
      root_domain: '28.al',
      reserved_prefixes: [],
      cooldown_hours: 24,
      min_quota: 0,
      min_used_quota: 0,
      require_email: false,
    })

    // Eligible regular direct user sees Become an Agent in sidebar & profile dropdown
    useAuthStore.getState().auth.setUser({
      id: 21,
      username: 'direct_novice',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })

    function Wrapper(props: { children: ReactNode }) {
      return (
        <QueryClientProvider client={qc}>{props.children}</QueryClientProvider>
      )
    }

    const sidebarHook = renderHook(() => useSidebarData(), { wrapper: Wrapper })
    const personalItems =
      sidebarHook.result.current.navGroups.find((g) => g.id === 'personal')
        ?.items ?? []
    expect(personalItems).toContainEqual(
      expect.objectContaining({
        title: 'Become an Agent',
        url: '/profile',
        hash: 'apply-agent',
      })
    )

    const { unmount } = await renderInRouter(ProfileDropdown, qc, '/dashboard')
    await user.click(screen.getByRole('button'))
    expect(await screen.findByText('Become an Agent')).toBeVisible()
    unmount()

    // Active agent sees Agent badge in ProfileHeader and ProfileDropdown + Agent Console shortcut
    useAuthStore.getState().auth.setUser({
      id: 22,
      username: 'active_agent',
      role: ROLE.USER,
      agent_info: { is_agent: true, is_sub_user: false, agent_id: 7 },
    })

    render(
      <ProfileHeader
        loading={false}
        profile={{
          id: 22,
          username: 'active_agent',
          display_name: 'Alice Owner',
          email: 'alice@example.com',
          role: ROLE.USER,
          status: 1,
          quota: 1000000,
          used_quota: 0,
          request_count: 0,
          group: 'default',
          aff_count: 0,
          aff_quota: 0,
          aff_history_quota: 0,
          created_time: 1700000000,
        }}
      />
    )
    expect(screen.getByText('Agent')).toBeVisible()
    cleanup()

    await renderInRouter(ProfileDropdown, qc, '/dashboard')
    await user.click(screen.getByRole('button'))
    expect(await screen.findByText('Agent')).toBeVisible()
    expect(screen.getByText('Agent Console')).toBeVisible()
    expect(screen.queryByText('Become an Agent')).toBeNull()
  })

  test('closed self-register on agent subdomain shows brand guidance and copyable contact_info', async () => {
    const site = makeImageAgentSite({
      allow_self_register: false,
      brand_name: 'Alice Image Studio',
      contact_info: 'WeChat: alice_art_vip',
    })
    useSystemConfigStore.getState().setConfig({ agentSite: site })

    const qc = createQueryClient()
    qc.setQueryData(STATUS_QUERY_KEY, {
      server_address: 'https://alice.28.al',
      register_enabled: true,
      agent_site: site,
    })

    await renderInRouter(SignUp, qc, '/sign-up')

    expect(await screen.findByText('Self-Registration Closed')).toBeVisible()
    expect(
      screen.getByText(
        'Self-registration is currently closed on this site. Please contact Alice Image Studio to open an account.'
      )
    ).toBeVisible()
    expect(screen.getByText('WeChat: alice_art_vip')).toBeVisible()
    expect(
      screen.queryByText(
        'New user registration has been disabled by administrator'
      )
    ).toBeNull()
  })

  test('AgentContactRechargeCard adapts wording when onlineTopUpEnabled is true and shows bookmark tip', () => {
    render(
      <AgentContactRechargeCard
        onlineTopUpEnabled
        agentInfo={{
          is_agent: false,
          is_sub_user: true,
          agent_brand_name: 'Alice Image Studio',
          agent_contact_info: 'support@alice.28.al',
          agent_subdomain_url: 'https://alice.28.al',
        }}
      />
    )

    expect(screen.getByText('Offline Top-Up & Billing Support')).toBeVisible()
    expect(
      screen.getByText(
        'Need offline top-up or billing support? Contact Alice Image Studio directly.'
      )
    ).toBeVisible()
    expect(
      screen.getByText(
        'Tip: Bookmark https://alice.28.al for quick access next time.'
      )
    ).toBeVisible()
  })

  test('AgentOnlineWallet displays explicit currency symbol on payable amounts', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/user/self') {
        return {
          data: {
            success: true,
            data: {
              id: 50,
              username: 'buyer1',
              quota: 0,
              used_quota: 0,
              request_count: 0,
              aff_quota: 0,
              aff_history_quota: 0,
              aff_count: 0,
              group: 'svip',
            },
          },
        }
      }
      return { data: { success: true, data: {} } }
    })
    vi.spyOn(walletApi, 'getTopupInfo').mockResolvedValue({
      success: true,
      data: {
        enable_online_topup: true,
        enable_stripe_topup: false,
        enable_creem_topup: false,
        enable_waffo_topup: false,
        enable_waffo_pancake_topup: false,
        enable_redemption: false,
        payment_compliance_confirmed: true,
        pay_methods: [{ name: 'Alipay', type: 'alipay', min_topup: 1 }],
        min_topup: 1,
        stripe_min_topup: 1,
        amount_options: [10],
        discount: {},
        topup_link: '',
      },
    })
    vi.spyOn(walletApi, 'calculateAmount').mockResolvedValue({
      message: 'success',
      data: '10.00',
    } as never)

    useAuthStore.getState().auth.setUser({
      id: 50,
      username: 'buyer1',
      role: ROLE.USER,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        allow_sub_online_topup: true,
        agent_brand_name: 'Alice Image Studio',
        agent_contact_info: 'support@alice.28.al',
        agent_subdomain_url: 'https://alice.28.al',
      },
    })

    const qc = createQueryClient()
    qc.setQueryData(STATUS_QUERY_KEY, {
      price: 1,
      quota_per_unit: 500000,
      quota_display_type: 'USD',
      usd_exchange_rate: 7.3,
    })

    await renderInRouter(() => <Wallet />, qc, '/wallet')

    expect(await screen.findByText('Pay ¥10')).toBeVisible()
    expect(screen.getByText('Offline Top-Up & Billing Support')).toBeVisible()
  })

  test('resolveWalletPayableCurrencySymbol only emits ¥ for unambiguous Epay and omits symbol for Waffo, Pancake, Stripe, and mixed configs', () => {
    // Epay-only
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        paymentMethodType: 'alipay',
      })
    ).toBe('¥')
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
      })
    ).toBe('¥')

    // Waffo + Epay mixed
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        enableWaffoTopup: true,
        paymentMethodType: 'waffo',
      })
    ).toBe('')
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        enableWaffoTopup: true,
        paymentMethodType: 'alipay',
      })
    ).toBe('¥')
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        enableWaffoTopup: true,
      })
    ).toBe('')

    // Waffo Pancake + Epay mixed
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        enableWaffoPancakeTopup: true,
        paymentMethodType: 'waffo_pancake',
      })
    ).toBe('')
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        enableWaffoPancakeTopup: true,
      })
    ).toBe('')

    // Stripe + Epay mixed & Stripe-only
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        enableStripeTopup: true,
        paymentMethodType: 'stripe',
      })
    ).toBe('')
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: true,
        enableStripeTopup: true,
        paymentMethodType: 'alipay',
      })
    ).toBe('¥')
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: false,
        enableStripeTopup: true,
        paymentMethodType: 'stripe',
      })
    ).toBe('')

    // Waffo-only (even if display currency is CNY, never emit ¥)
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: false,
        enableWaffoTopup: true,
        paymentMethodType: 'waffo',
      })
    ).toBe('')
    expect(
      resolveWalletPayableCurrencySymbol({
        enableOnlineTopup: false,
        enableWaffoTopup: true,
      })
    ).toBe('')
  })

  test('SignUp renders loading placeholder instead of mounting SignUpForm while /api/status is cold-loading', async () => {
    // Keep /api/status pending indefinitely to simulate cold start
    vi.spyOn(api, 'get').mockImplementation(
      () => new Promise(() => undefined) as never
    )

    const qc = createQueryClient()
    await renderInRouter(SignUp, qc, '/sign-up')

    expect(screen.getByLabelText('Loading...')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Create account' })).toBeNull()
    expect(screen.queryByLabelText('Username')).toBeNull()
  })

  test('ApplyAgentCard, ProfileHeader, and ProfileDropdown reflect Active, Suspended, and Disabled agent states accurately', async () => {
    const user = userEvent.setup()
    const qc = createQueryClient()
    qc.setQueryData(STATUS_QUERY_KEY, {})

    const baseProfile = {
      id: 30,
      username: 'agent_state_user',
      display_name: 'Agent State',
      email: 'state@example.com',
      role: ROLE.USER,
      status: 1,
      quota: 0,
      used_quota: 0,
      request_count: 0,
      group: 'default',
      aff_count: 0,
      aff_quota: 0,
      aff_history_quota: 0,
      created_time: 1700000000,
    }

    // SUSPENDED: hides Open Site, keeps Open Agent Console, shows Suspended title & warning badge
    useAuthStore.getState().auth.setUser({
      id: 30,
      username: 'agent_state_user',
      role: ROLE.USER,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 8,
        agent_code: 'AG-10008',
        agent_status: AGENT_STATUS.SUSPENDED,
        subdomain_url: 'https://suspended.28.al',
      },
    })

    const suspendedView = await renderInRouter(
      () => <ApplyAgentCard />,
      qc,
      '/profile'
    )
    expect(await screen.findByText('Agent Account Suspended')).toBeVisible()
    expect(screen.getByText('Suspended')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Open Site' })).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Open Agent Console' })
    ).toBeVisible()
    suspendedView.unmount()

    // DISABLED: hides BOTH Open Site and Open Agent Console, ProfileDropdown hides Agent Console, ProfileHeader uses danger variant
    useAuthStore.getState().auth.setUser({
      id: 30,
      username: 'agent_state_user',
      role: ROLE.USER,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 8,
        agent_code: 'AG-10008',
        agent_status: AGENT_STATUS.DISABLED,
        subdomain_url: 'https://disabled.28.al',
      },
    })

    const disabledView = await renderInRouter(
      () => <ApplyAgentCard />,
      qc,
      '/profile'
    )
    expect(await screen.findByText('Agent Account Disabled')).toBeVisible()
    expect(screen.getByText('Disabled')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Open Site' })).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Open Agent Console' })
    ).toBeNull()
    disabledView.unmount()

    const headerView = render(
      <ProfileHeader loading={false} profile={baseProfile} />
    )
    const agentBadge = screen.getByText('Agent').closest('[data-slot="status-badge"]')
    expect(agentBadge).not.toHaveClass('text-success')
    headerView.unmount()

    await renderInRouter(ProfileDropdown, qc, '/dashboard')
    await user.click(screen.getByRole('button'))
    expect(await screen.findByText('Agent')).toBeVisible()
    expect(screen.queryByText('Agent Console')).toBeNull()
  })

  test('useAgentSelfApplyEnabled waits for systemConfigLoading and suppresses global error toasts on eligibility failure', async () => {
    const toastErrorSpy = vi.spyOn(toast, 'error')
    const eligSpy = vi
      .spyOn(agentApi, 'getAgentApplicationEligibility')
      .mockRejectedValue(new Error('transient error'))

    useAuthStore.getState().auth.setUser({
      id: 41,
      username: 'cold_user',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })

    // While systemConfigStore is loading, eligibility must NOT fire
    useSystemConfigStore.getState().setLoading(true)
    const appQc = createAppQueryClient()
    function Wrapper(props: { children: ReactNode }) {
      return (
        <QueryClientProvider client={appQc}>
          {props.children}
        </QueryClientProvider>
      )
    }

    const hook = renderHook(() => useAgentSelfApplyEnabled(), {
      wrapper: Wrapper,
    })
    expect(hook.result.current).toBe(false)
    expect(eligSpy).not.toHaveBeenCalled()

    // Once systemConfig finishes loading, failure must NOT trigger global toast.error
    act(() => {
      useSystemConfigStore.getState().setLoading(false)
    })
    await vi.waitFor(() => {
      expect(eligSpy).toHaveBeenCalledTimes(1)
    })
    expect(toastErrorSpy).not.toHaveBeenCalled()
    appQc.clear()
  })

  test('checkIsActive matches hash shortcuts across query params and curl/backdrop helpers escape shell and JS quotes', () => {
    const hashItem = {
      title: 'Become an Agent',
      url: '/profile',
      hash: 'apply-agent',
    }
    expect(checkIsActive('/profile#apply-agent', hashItem)).toBe(true)
    expect(checkIsActive('/profile?tab=1#apply-agent', hashItem)).toBe(true)
    expect(checkIsActive('/profile?tab=1', hashItem)).toBe(false)
    expect(checkIsActive('/profile#other', hashItem)).toBe(false)

    const curl = buildOverviewCurlCommand({
      endpoint: "https://alice.28.al/v1/chat/completions?x='1'",
      apiKey: "sk-abc'123",
      model: "evil'$(id)",
      scenario: 'chat',
    })
    expect(curl).toContain(
      "curl 'https://alice.28.al/v1/chat/completions?x='\\''1'\\'''"
    )
    expect(curl).toContain("'Authorization: Bearer sk-abc'\\''123'")
    expect(curl).toContain(`"model":"evil'\\''$(id)"`)

    const site = makeImageAgentSite()
    if (site.portal_config) {
      site.portal_config.api_guide.recommended_model = "model'\\test"
    }
    const backdrop = buildSetupGuideBackdropCode('default', site)
    expect(backdrop).toContain("model: 'model\\'\\\\test',")
  })

  test('overview guide helper generates /v1/images/generations for image scenario and OverviewDashboard hides disabled playground step', async () => {
    const site = makeImageAgentSite()
    const guide = resolveOverviewRequestGuide({
      agentSite: site,
      apiInfoUrl: 'https://alice.28.al/v1',
      availableModels: ['black-forest-labs/flux-1.1-pro', 'dall-e-3'],
      origin: 'https://alice.28.al',
    })
    expect(guide).toEqual({
      endpoint: 'https://alice.28.al/v1/images/generations',
      model: 'dall-e-3',
      scenario: 'image',
    })

    const curl = buildOverviewCurlCommand({
      endpoint: guide.endpoint,
      apiKey: 'sk-test',
      model: guide.model,
      scenario: guide.scenario,
    })
    expect(curl).toContain('https://alice.28.al/v1/images/generations')
    expect(curl).toContain('"model":"dall-e-3"')
    expect(curl).toContain('"prompt":')
    expect(curl).not.toContain('/chat/completions')

    const backdrop = buildSetupGuideBackdropCode('gpt-4.1-mini', site)
    expect(backdrop).toContain('dall-e-3')
    expect(backdrop).not.toContain('gpt-4.1-mini')

    // Render OverviewDashboard with agentSite + playground disabled in SidebarModulesAdmin
    useSystemConfigStore.getState().setConfig({ agentSite: site })
    useAuthStore.getState().auth.setUser({
      id: 60,
      username: 'buyer_img',
      role: ROLE.USER,
      quota: 0,
      used_quota: 0,
      request_count: 0,
    })

    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      switch (url) {
        case '/api/token/?p=1&size=10':
          return {
            data: {
              success: true,
              data: { items: [{ id: 1, name: 'Image Key', key: 'abc', status: 1 }] },
            },
          }
        case '/api/status':
          return {
            data: {
              data: {
                agent_site: site,
                api_info_enabled: true,
                api_info: [{ id: 1, route: 'Alice', url: 'https://alice.28.al/v1' }],
                announcements_enabled: false,
                faq_enabled: false,
                uptime_kuma_enabled: false,
                SidebarModulesAdmin: JSON.stringify({
                  chat: { enabled: true, playground: false, chat: false },
                }),
              },
            },
          }
        case '/api/user/models':
          return {
            data: {
              success: true,
              data: ['black-forest-labs/flux-1.1-pro', 'dall-e-3'],
            },
          }
        case '/api/data/self':
          return { data: { success: true, data: [] } }
        default:
          return { data: { success: true, data: {} } }
      }
    })

    const qc = createQueryClient()
    const { container } = await renderInRouter(
      OverviewDashboard,
      qc,
      '/dashboard/overview'
    )

    expect(await screen.findByText('First API request')).toBeVisible()
    expect(container.textContent).toContain('/v1/images/generations')
    expect(container.textContent).toContain('dall-e-3')
    expect(container.textContent).not.toContain('gpt-4.1-mini')
    expect(screen.queryByText('Send a request')).toBeNull()
  })

  test('NotificationPopover shows Site Announcements and hides empty Timeline tab on agent subdomains', () => {
    const site = makeImageAgentSite()
    useSystemConfigStore.getState().setConfig({ agentSite: site })

    const { rerender } = render(
      <NotificationPopover
        open
        onOpenChange={() => undefined}
        unreadCount={1}
        activeTab='notice'
        onTabChange={() => undefined}
        notice='Welcome to Alice Image Studio!'
        announcements={[]}
        loading={false}
      />
    )

    expect(screen.getByText('Site Announcements')).toBeInTheDocument()
    expect(screen.getByText('Latest site notices and updates')).toBeInTheDocument()
    expect(screen.getByText('Welcome to Alice Image Studio!')).toBeInTheDocument()
    expect(screen.queryByRole('tab', { name: 'Timeline' })).toBeNull()

    // On primary site, System Announcements and Timeline tab remain visible
    useSystemConfigStore.getState().setConfig({ agentSite: undefined })
    rerender(
      <NotificationPopover
        open
        onOpenChange={() => undefined}
        unreadCount={0}
        activeTab='notice'
        onTabChange={() => undefined}
        notice='Main notice'
        announcements={[]}
        loading={false}
      />
    )
    expect(screen.getByText('System Announcements')).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Timeline' })).toBeInTheDocument()
  })

  test('PublicHeader exposes notification bell, language switcher, and primary Sign In CTA on mobile', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/notice') {
        return { data: { success: true, data: 'Opening notice' } }
      }
      return { data: { success: true, data: {} } }
    })

    const qc = createQueryClient()
    qc.setQueryData(STATUS_QUERY_KEY, {
      announcements_enabled: false,
    })

    const { container } = await renderInRouter(
      () => <PublicHeader showLanguageSwitcher showNotifications showAuthButtons />,
      qc
    )

    // Both desktop and mobile headers render Notifications + Change language controls
    expect(
      screen.getAllByRole('button', { name: 'Notifications' }).length
    ).toBeGreaterThanOrEqual(2)
    expect(
      screen.getAllByRole('button', { name: 'Change language' }).length
    ).toBeGreaterThanOrEqual(2)

    const mobileSignInLink = container.querySelector(
      'a.bg-primary.text-primary-foreground[href="/sign-in"]'
    )
    expect(mobileSignInLink).not.toBeNull()
  })
})
