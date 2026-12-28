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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import * as authApi from '@/features/auth/api'
import { verify as verifySecurity } from '@/features/auth/secure-verification/api'
import { UserAuthForm } from '@/features/auth/sign-in/components/user-auth-form'
import { SignUpForm } from '@/features/auth/sign-up/components/sign-up-form'
import type { SystemStatus } from '@/features/auth/types'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { api } from '@/lib/api'
import { AgentOAuthCallbackPage } from '@/routes/oauth/agent-callback'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import * as agentApi from '../api'
import { AgentSiteConfigTab } from '../console/site-config-tab'
import * as agentOAuth from '../lib/agent-oauth'
import { createDefaultAgentPortalConfig } from '../lib/portal-theme'
import type { AgentSiteConfig } from '../types'

const mockNavigate = vi.fn()
const mockHandleLoginResult = vi.fn()
let mockRouteSearch: { ticket?: string } = {}

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    useNavigate: () => mockNavigate,
    useSearch: () => mockRouteSearch,
    Link: ({
      children,
      to,
      className,
    }: {
      children: React.ReactNode
      to: string
      className?: string
    }) => (
      <a href={to} className={className}>
        {children}
      </a>
    ),
  }
})

vi.mock('@/features/auth/hooks/use-auth-redirect', () => ({
  useAuthRedirect: () => ({
    handleLoginResult: mockHandleLoginResult,
    redirectToLogin: vi.fn(),
  }),
}))

function createWrapper(status?: SystemStatus) {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
  if (status) {
    queryClient.setQueryData(STATUS_QUERY_KEY, status)
  }
  return function Wrapper({ children }: { children: React.ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    )
  }
}

const googleProvider = {
  id: 11,
  name: 'Google',
  slug: 'google',
  icon: '',
  client_id: 'google-client-id',
  authorization_endpoint: 'https://accounts.google.com/o/oauth2/v2/auth',
  scopes: 'openid email profile',
}

const baseAgentStatus: SystemStatus = {
  system_name: 'Alice Studio',
  register_enabled: true,
  password_login_enabled: true,
  password_register_enabled: true,
  agent_oauth_enabled: true,
  agent_site: {
    prefix: 'alice',
    brand_name: 'Alice Studio',
    logo_url: '',
    footer_html: '',
    contact_info: '',
    allow_self_register: true,
    allow_oauth_login: true,
    enforce_api_host_isolation: false,
  },
  custom_oauth_providers: [googleProvider],
}

beforeEach(() => {
  vi.clearAllMocks()
  mockRouteSearch = {}
  window.sessionStorage.clear()
  window.localStorage.clear()
  window.history.replaceState({}, '', '/')
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useSystemConfigStore.getState().setConfig({ agentSite: undefined })
})

describe('Agent subdomain OAuth login & sign-up visibility and start routing', () => {
  test('renders Google login button on agent subdomain when custom_oauth_providers is present and routes click through startAgentOAuth', async () => {
    const user = userEvent.setup()
    vi.spyOn(authApi, 'logout').mockResolvedValue({
      success: true,
      message: '',
    })
    const startSpy = vi.spyOn(agentOAuth, 'startAgentOAuth').mockResolvedValue({
      authorization_url:
        'https://accounts.google.com/o/oauth2/v2/auth?state=s1',
      state: 's1',
      expires_at: Math.floor(Date.now() / 1000) + 600,
    })
    const openSpy = vi.spyOn(window, 'open').mockReturnValue(null)

    render(<UserAuthForm redirectTo='/dashboard/tokens' />, {
      wrapper: createWrapper(baseAgentStatus),
    })

    const googleBtn = screen.getByRole('button', {
      name: /Continue with Google/i,
    })
    await user.click(googleBtn)

    await waitFor(() => {
      expect(startSpy).toHaveBeenCalledWith({
        provider: 'google',
        intent: 'login',
      })
    })
    expect(openSpy).toHaveBeenCalledWith(
      'https://accounts.google.com/o/oauth2/v2/auth?state=s1',
      '_self'
    )
    expect(agentOAuth.consumeAgentOAuthLoginRedirect()).toBe(
      '/dashboard/tokens'
    )
  })

  test('hides OAuth buttons on agent subdomain when custom_oauth_providers is stripped', () => {
    const strippedStatus: SystemStatus = {
      ...baseAgentStatus,
      agent_oauth_enabled: false,
      custom_oauth_providers: undefined,
    }

    render(<UserAuthForm />, {
      wrapper: createWrapper(strippedStatus),
    })

    expect(
      screen.queryByRole('button', { name: /Continue with Google/i })
    ).not.toBeInTheDocument()
  })

  test('SignUpForm shows custom OAuth button when enabled on agent subdomain and hides when stripped', () => {
    const { unmount } = render(<SignUpForm />, {
      wrapper: createWrapper(baseAgentStatus),
    })
    expect(
      screen.getByRole('button', { name: /Continue with Google/i })
    ).toBeInTheDocument()
    unmount()

    render(<SignUpForm />, {
      wrapper: createWrapper({
        ...baseAgentStatus,
        custom_oauth_providers: undefined,
      }),
    })
    expect(
      screen.queryByRole('button', { name: /Continue with Google/i })
    ).not.toBeInTheDocument()
  })
})

describe('AgentOAuthCallbackPage (/oauth/agent-callback)', () => {
  test('strips ?ticket from URL immediately, exchanges ticket, and invokes handleLoginResult', async () => {
    window.history.replaceState(
      {},
      '',
      '/oauth/agent-callback?ticket=opaque-ticket-123'
    )
    mockRouteSearch = { ticket: 'opaque-ticket-123' }
    agentOAuth.rememberAgentOAuthLoginRedirect('/dashboard/usage')

    const replaceSpy = vi.spyOn(window.history, 'replaceState')
    const exchangeSpy = vi
      .spyOn(agentOAuth, 'exchangeAgentOAuthTicket')
      .mockResolvedValue({
        success: true,
        message: '',
        data: {
          access_token: 'tok-abc',
          token_type: 'Bearer',
          access_expires_at: Math.floor(Date.now() / 1000) + 900,
          session: {
            sid: 'sid-1',
            login_method: 'oauth:google',
            created_at: 1,
            expires_at: 9999999999,
            current: true,
          },
          user: { id: 42, username: 'google_42', role: 1 },
        } as never,
      })
    mockHandleLoginResult.mockResolvedValue(true)

    render(<AgentOAuthCallbackPage />, {
      wrapper: createWrapper(baseAgentStatus),
    })

    await waitFor(() => {
      expect(exchangeSpy).toHaveBeenCalledWith('opaque-ticket-123', {
        authenticated: false,
      })
    })
    expect(replaceSpy).toHaveBeenCalledWith({}, '', '/oauth/agent-callback')
    expect(window.location.search).toBe('')
    expect(mockHandleLoginResult).toHaveBeenCalledWith(
      expect.objectContaining({ access_token: 'tok-abc' }),
      '/dashboard/usage'
    )
  })

  test('renders translated message_key + message_params error state with Back to sign in button when exchange fails', async () => {
    window.history.replaceState({}, '', '/oauth/agent-callback?ticket=bad-tk')
    mockRouteSearch = { ticket: 'bad-tk' }

    vi.spyOn(agentOAuth, 'exchangeAgentOAuthTicket').mockResolvedValue({
      success: false,
      message: 'Failed to get token from Google, please check settings',
      message_key: 'Failed to get token from {{provider}}, please check settings',
      message_params: { provider: 'Google' },
    } as never)

    render(<AgentOAuthCallbackPage />, {
      wrapper: createWrapper(baseAgentStatus),
    })

    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Google')
    expect(
      screen.getByRole('button', { name: /Back to sign in/i })
    ).toBeInTheDocument()
  })

  test('posts ticket back to same-origin opener in popup bind mode and closes on result', async () => {
    window.history.replaceState(
      {},
      '',
      '/oauth/agent-callback?ticket=popup-bind-tk'
    )
    mockRouteSearch = { ticket: 'popup-bind-tk' }
    agentOAuth.markAgentOAuthPopup(window.sessionStorage, 'google', 'bind')

    const postMessageSpy = vi.fn()
    const fakeOpener = { closed: false, postMessage: postMessageSpy }
    const origOpener = Object.getOwnPropertyDescriptor(window, 'opener')
    Object.defineProperty(window, 'opener', {
      configurable: true,
      value: fakeOpener,
    })
    const closeSpy = vi.spyOn(window, 'close').mockImplementation(() => {})

    try {
      render(<AgentOAuthCallbackPage />, {
        wrapper: createWrapper(baseAgentStatus),
      })

      await waitFor(() => {
        expect(postMessageSpy).toHaveBeenCalledWith(
          {
            type: agentOAuth.AGENT_OAUTH_POPUP_TICKET_MESSAGE,
            intent: 'bind',
            provider: 'google',
            ticket: 'popup-bind-tk',
          },
          window.location.origin
        )
      })

      window.dispatchEvent(
        new MessageEvent('message', {
          origin: window.location.origin,
          source: fakeOpener as unknown as MessageEventSource,
          data: {
            type: agentOAuth.AGENT_OAUTH_POPUP_RESULT_MESSAGE,
            intent: 'bind',
            provider: 'google',
            success: true,
          },
        })
      )

      await waitFor(() => {
        expect(closeSpy).toHaveBeenCalled()
      })
    } finally {
      if (origOpener) {
        Object.defineProperty(window, 'opener', origOpener)
      } else {
        Object.defineProperty(window, 'opener', {
          configurable: true,
          value: null,
        })
      }
    }
  })
})

describe('AgentSiteConfigTab allow_oauth_login toggle', () => {
  test('defaults allow_oauth_login switch ON with white-label disclosure and persists false when toggled off', async () => {
    const user = userEvent.setup()
    const siteCfg: AgentSiteConfig = {
      agent_id: 1,
      subdomain_prefix: 'alice',
      subdomain_url: 'https://alice.28.al',
      api_base_url: 'https://alice.28.al/v1',
      brand_name: 'Alice Studio',
      logo_url: '',
      footer_html: '',
      contact_info: '',
      allow_self_register: 1,
      default_template_id: 0,
      register_welcome_quota: 0,
      enforce_api_host_isolation: 0,
      agent_oauth_enabled: true,
      portal_config: createDefaultAgentPortalConfig(),
    }

    vi.spyOn(agentApi, 'getAgentSiteConfig').mockResolvedValue(siteCfg)
    vi.spyOn(agentApi, 'listAgentPricingTemplates').mockResolvedValue([])
    const updateSpy = vi
      .spyOn(agentApi, 'updateAgentSiteConfig')
      .mockResolvedValue(siteCfg)

    render(<AgentSiteConfigTab readOnly={false} />, {
      wrapper: createWrapper(baseAgentStatus),
    })

    const toggle = await screen.findByRole('switch', {
      name: /Allow Third-Party Login/i,
    })
    expect(toggle).toHaveAttribute('aria-checked', 'true')
    expect(screen.getByText(/unified platform OAuth app name/i)).toBeVisible()

    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-checked', 'false')

    const saveBtn = screen.getByRole('button', { name: /Save Changes/i })
    await user.click(saveBtn)

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          portal_config: expect.objectContaining({
            allow_oauth_login: false,
          }),
        })
      )
    })
  })
})

describe('Step-up OAuth verification routing on agent subdomains', () => {
  test('routes secure-verification oauth method through verifyAgentOAuth when config.agentSite is set', async () => {
    useSystemConfigStore.getState().setConfig({
      agentSite: baseAgentStatus.agent_site,
    })
    const expectedProof = {
      proof_token: 'proof-agent-oauth-1',
      expires_at: Math.floor(Date.now() / 1000) + 300,
      method: 'oauth' as const,
      scope: 'account.password.set' as const,
    }
    const verifySpy = vi
      .spyOn(agentOAuth, 'verifyAgentOAuth')
      .mockResolvedValue(expectedProof)

    const controller = new AbortController()
    const proof = await verifySecurity(
      { method: 'oauth', provider: 'google' },
      { scope: 'account.password.set' },
      false,
      controller.signal
    )

    expect(verifySpy).toHaveBeenCalledWith(
      'google',
      { scope: 'account.password.set' },
      controller.signal
    )
    expect(proof).toEqual(expectedProof)
  })
})

describe('P0-2 & P2-3: Real Axios http-client interceptor for anonymous exchange & popup marker cleanup', () => {
  test('anonymous exchangeAgentOAuthTicket dispatches POST /api/agent/oauth/exchange with withCredentials=true without calling /api/user/auth/refresh', async () => {
    useAuthStore.getState().auth.reset()

    const calledUrls: string[] = []
    const originalAdapter = api.defaults.adapter
    api.defaults.adapter = async (config) => {
      calledUrls.push(`${config.method?.toUpperCase()} ${config.url}`)
      expect(config.withCredentials).toBe(true)
      expect(config.singleUseAuthorization).toBeUndefined()
      expect(config.skipAuthRefresh).toBe(true)
      return {
        data: {
          success: true,
          message: '',
          data: {
            access_token: 'anon-exchange-token',
            token_type: 'Bearer',
            access_expires_at: Math.floor(Date.now() / 1000) + 900,
            session: {
              sid: 'sid-anon',
              login_method: 'oauth:google',
              created_at: 1,
              expires_at: 9999999999,
              current: true,
            },
            user: { id: 99, username: 'google_99', role: 1 },
          },
        },
        status: 200,
        statusText: 'OK',
        headers: {},
        config,
      }
    }

    try {
      const res = await agentOAuth.exchangeAgentOAuthTicket('anon-ticket-1')
      expect(res.success).toBe(true)
      expect(calledUrls).toEqual(['POST /api/agent/oauth/exchange'])
      expect(
        calledUrls.some((u) => u.includes('/api/user/auth/refresh'))
      ).toBe(false)
    } finally {
      api.defaults.adapter = originalAdapter
    }
  })

  test('readAgentOAuthPopupMarker removes the stored marker on consumption', () => {
    expect(
      agentOAuth.markAgentOAuthPopup(window.sessionStorage, 'google', 'verify')
    ).toBe(true)
    expect(
      agentOAuth.readAgentOAuthPopupMarker(window.sessionStorage)
    ).toEqual({ provider: 'google', intent: 'verify' })
    expect(
      agentOAuth.readAgentOAuthPopupMarker(window.sessionStorage)
    ).toBeNull()
  })
})
