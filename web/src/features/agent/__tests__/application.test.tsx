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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { AdminAgentApplicationsTab } from '../admin/applications-tab'
import { ApproveApplicationDialog } from '../admin/approve-application-dialog'
import * as agentApi from '../api'
import { ApplyAgentCard } from '../application/apply-agent-card'
import { ApplyAgentDialog } from '../application/apply-agent-dialog'
import { isSafeHttpsUrl, parseQuotaFromInput } from '../lib/helpers'
import { parsePositiveDecimal } from '../lib/pricing'
import type { AgentApplicationRow } from '../types'

beforeEach(() => {
  useSystemConfigStore.getState().setLoading(false)
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
  useSystemConfigStore.getState().setConfig({
    agentSite: undefined,
  })
  useSystemConfigStore.getState().setLoading(false)
})

function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
}

async function renderApplyAgentCard(
  queryClient = createTestQueryClient(),
  initialPath = '/profile'
) {
  const router = createRouter({
    routeTree: createRootRoute({ component: ApplyAgentCard }),
    history: createMemoryHistory({ initialEntries: [initialPath] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

const samplePendingApp: AgentApplicationRow = {
  id: 42,
  user_id: 108,
  status: 'pending',
  desired_name: 'Pixel Studio',
  desired_prefix: 'pixelstudio',
  contact_info: 'wechat:pixel_owner',
  apply_reason: 'Image generation customers',
  reviewer_user_id: 0,
  review_remark: '',
  approved_agent_id: 0,
  reviewed_at: 0,
  created_at: 1735000000,
  updated_at: 1735000000,
  username: 'pixel_user',
  display_name: 'Pixel User',
  email: 'pixel@example.com',
  user_quota: 500000,
  user_used_quota: 100000,
  user_status: 1,
  reviewer_username: '',
  approved_agent_code: '',
  approved_subdomain_url: '',
}

describe('self-service agent application UI and root approval workflow', () => {
  test('ApplyAgentCard shows Active Agent Account for existing agents and is hidden for sub-users and agent subdomains without calling eligibility API', async () => {
    const eligSpy = vi.spyOn(agentApi, 'getAgentApplicationEligibility')

    // Existing agent on primary site sees post-approval Active Agent Account card (zero eligibility API calls)
    useAuthStore.getState().auth.setUser({
      id: 10,
      username: 'agent_owner',
      role: ROLE.USER,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 1,
        agent_code: 'AG-10001',
        agent_brand_name: 'Alice Studio',
        subdomain_url: 'https://alice.28.al',
      },
    })
    await renderApplyAgentCard()
    expect(await screen.findByText('Active Agent Account')).toBeVisible()
    expect(screen.getByText('Alice Studio')).toBeVisible()
    expect(screen.getByText('AG-10001')).toBeVisible()
    expect(screen.getByText('https://alice.28.al')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Open Site' })).toHaveAttribute(
      'href',
      'https://alice.28.al'
    )
    expect(
      screen.getByRole('button', { name: 'Open Agent Console' })
    ).toHaveAttribute('href', '/agent/overview')
    cleanup()

    // Sub-user
    useAuthStore.getState().auth.setUser({
      id: 11,
      username: 'sub_customer',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: true, sub_user_agent_id: 1 },
    })
    const { container: c2 } = await renderApplyAgentCard()
    expect(c2.firstChild).toBeNull()
    cleanup()

    // Direct user on agent subdomain
    useAuthStore.getState().auth.setUser({
      id: 12,
      username: 'direct_user',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })
    useSystemConfigStore.getState().setConfig({
      agentSite: {
        prefix: 'alice',
        brand_name: 'Alice AI',
        logo_url: '',
        footer_html: '',
        contact_info: '',
        allow_self_register: true,
        enforce_api_host_isolation: false,
      },
    })
    const { container: c3 } = await renderApplyAgentCard()
    expect(c3.firstChild).toBeNull()
    expect(eligSpy).not.toHaveBeenCalled()
  })

  test('ApplyAgentCard displays rejection reason and cooldown info during rejection cooldown', async () => {
    useAuthStore.getState().auth.setUser({
      id: 108,
      username: 'direct_user',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })

    const futureCooldown = Math.floor(Date.now() / 1000) + 7200
    vi.spyOn(agentApi, 'getAgentApplicationEligibility').mockResolvedValue({
      enabled: true,
      eligible: false,
      reason_code: 'REJECT_COOLDOWN',
      reason: 'Please wait until the rejection cooldown ends before reapplying',
      cooldown_until: futureCooldown,
      root_domain: '28.al',
      reserved_prefixes: ['admin', 'new'],
      cooldown_hours: 24,
      min_quota: 0,
      min_used_quota: 0,
      require_email: false,
    })
    vi.spyOn(agentApi, 'listMyAgentApplications').mockResolvedValue([
      {
        ...samplePendingApp,
        status: 'rejected',
        review_remark: 'Please include expected monthly volume',
        reviewed_at: Math.floor(Date.now() / 1000) - 3600,
      },
    ])

    await renderApplyAgentCard()

    expect(
      await screen.findByText('Previous Application Rejected')
    ).toBeVisible()
    expect(
      screen.getByText(/Please include expected monthly volume/)
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Apply to Become an Agent' })
    ).toBeNull()
  })

  test('ApplyAgentCard allows withdrawing a pending application via ConfirmDialog', async () => {
    const user = userEvent.setup()
    useAuthStore.getState().auth.setUser({
      id: 108,
      username: 'direct_user',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })

    vi.spyOn(agentApi, 'getAgentApplicationEligibility').mockResolvedValue({
      enabled: true,
      eligible: false,
      reason_code: 'PENDING_APPLICATION_EXISTS',
      reason: 'You already have a pending agent application',
      pending_application_id: samplePendingApp.id,
      root_domain: '28.al',
      reserved_prefixes: ['admin'],
      cooldown_hours: 24,
      min_quota: 0,
      min_used_quota: 0,
      require_email: false,
    })
    vi.spyOn(agentApi, 'listMyAgentApplications').mockResolvedValue([
      samplePendingApp,
    ])
    const withdrawSpy = vi
      .spyOn(agentApi, 'withdrawAgentApplication')
      .mockResolvedValue({
        ...samplePendingApp,
        status: 'withdrawn',
      })

    await renderApplyAgentCard()

    await user.click(
      await screen.findByRole('button', { name: 'Withdraw Application' })
    )
    expect(await screen.findByText('Withdraw Agent Application')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Withdraw' }))

    await waitFor(() => {
      expect(withdrawSpy).toHaveBeenCalledWith(samplePendingApp.id)
    })
  })

  test('ApproveApplicationDialog prefills applicant fields, preserves idempotency_key on retry, and rotates it when fund amount changes', async () => {
    const user = userEvent.setup()
    const capturedKeys: Array<string | undefined> = []

    vi.spyOn(agentApi, 'getAdminReservedPrefixes').mockResolvedValue({
      root_domain: '28.al',
      primary_domain: 'new.28.al',
      builtin: ['admin', 'new'],
      env_configured: [],
      merged: ['admin', 'new'],
    })
    vi.spyOn(agentApi, 'listPlatformPricingModels').mockResolvedValue([])
    vi.spyOn(agentApi, 'listAdminPlatformGroups').mockResolvedValue(['default'])

    vi.spyOn(agentApi, 'approveAdminAgentApplication')
      .mockImplementationOnce(async (_id, payload) => {
        capturedKeys.push(payload.idempotency_key)
        throw new Error('transient network error')
      })
      .mockImplementationOnce(async (_id, payload) => {
        capturedKeys.push(payload.idempotency_key)
        throw new Error('still failing')
      })
      .mockImplementationOnce(async (_id, payload) => {
        capturedKeys.push(payload.idempotency_key)
        return {
          application: { ...samplePendingApp, status: 'approved' },
          agent: {
            subdomain_url: 'https://pixelstudio.28.al',
          } as never,
          fund_ledger: null,
        }
      })

    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <ApproveApplicationDialog
          open
          onOpenChange={() => undefined}
          application={samplePendingApp}
        />
      </QueryClientProvider>
    )

    expect(screen.getByLabelText('Agent Name')).toHaveValue('Pixel Studio')
    expect(screen.getByLabelText('Final Subdomain Prefix')).toHaveValue(
      'pixelstudio'
    )
    expect(screen.getByLabelText('Contact Info')).toHaveValue(
      'wechat:pixel_owner'
    )

    const fundInput = screen.getByLabelText('Initial Platform Fund (Optional)')
    await user.type(fundInput, '10')
    await user.click(
      screen.getByRole('button', { name: 'Approve & Activate Agent' })
    )
    await waitFor(() => expect(capturedKeys).toHaveLength(1))
    expect(capturedKeys[0]).toBeTruthy()

    // Retry with identical amount reuses the exact same idempotency_key.
    await user.click(
      screen.getByRole('button', { name: 'Approve & Activate Agent' })
    )
    await waitFor(() => expect(capturedKeys).toHaveLength(2))
    expect(capturedKeys[1]).toBe(capturedKeys[0])

    // Changing fund amount rotates idempotency_key to prevent 409 conflict.
    await user.clear(fundInput)
    await user.type(fundInput, '25')
    await user.click(
      screen.getByRole('button', { name: 'Approve & Activate Agent' })
    )
    await waitFor(() => expect(capturedKeys).toHaveLength(3))
    expect(capturedKeys[2]).not.toBe(capturedKeys[0])
  })

  test('AdminAgentApplicationsTab hides Approve and Reject actions for non-root admins', async () => {
    vi.spyOn(agentApi, 'listAdminAgentApplications').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      pending_count: 1,
      items: [samplePendingApp],
    })

    const { rerender } = render(
      <QueryClientProvider client={createTestQueryClient()}>
        <AdminAgentApplicationsTab isRoot={false} />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Pixel Studio')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Approve' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Reject' })).toBeNull()

    rerender(
      <QueryClientProvider client={createTestQueryClient()}>
        <AdminAgentApplicationsTab isRoot />
      </QueryClientProvider>
    )
    expect(await screen.findByRole('button', { name: 'Approve' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Reject' })).toBeVisible()
  })

  test('ApplyAgentCard renders error retry when mineQuery fails and still shows cooldown when history is empty', async () => {
    const user = userEvent.setup()
    useAuthStore.getState().auth.setUser({
      id: 108,
      username: 'direct_user',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })

    const futureCooldown = Math.floor(Date.now() / 1000) + 5400
    vi.spyOn(agentApi, 'getAgentApplicationEligibility').mockResolvedValue({
      enabled: true,
      eligible: false,
      reason_code: 'REJECT_COOLDOWN',
      reason: 'Please wait until the rejection cooldown ends before reapplying',
      cooldown_until: futureCooldown,
      root_domain: '28.al',
      reserved_prefixes: ['admin'],
      cooldown_hours: 24,
      min_quota: 0,
      min_used_quota: 0,
      require_email: false,
    })

    const mineSpy = vi
      .spyOn(agentApi, 'listMyAgentApplications')
      .mockRejectedValueOnce(new Error('network error'))
      .mockResolvedValueOnce([])

    await renderApplyAgentCard()

    // Even when mineQuery errors, cooldown banner and Retry button are shown (never an empty card).
    expect(
      await screen.findByText('Reapplication Cooldown Active')
    ).toBeVisible()
    const retryBtn = await screen.findByRole('button', { name: 'Retry' })
    expect(retryBtn).toBeVisible()

    // After retrying and receiving empty history [], cooldown alert still renders from eligibility.cooldown_until.
    await user.click(retryBtn)
    await waitFor(() => expect(mineSpy).toHaveBeenCalledTimes(2))
    expect(
      await screen.findByText('Reapplication Cooldown Active')
    ).toBeVisible()
  })

  test('ApproveApplicationDialog blocks submission when reference queries fail and recovers on retry', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentApi, 'getAdminReservedPrefixes').mockResolvedValue({
      root_domain: '28.al',
      primary_domain: 'new.28.al',
      builtin: ['admin', 'new'],
      env_configured: [],
      merged: ['admin', 'new'],
    })
    const modelsSpy = vi
      .spyOn(agentApi, 'listPlatformPricingModels')
      .mockRejectedValueOnce(new Error('models unavailable'))
      .mockResolvedValueOnce([
        {
          model_name: 'gpt-image-1',
          quota_type: 1,
          model_price: 0.04,
          model_ratio: 0,
        },
      ])
    vi.spyOn(agentApi, 'listAdminPlatformGroups').mockResolvedValue(['default'])

    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <ApproveApplicationDialog
          open
          onOpenChange={() => undefined}
          application={samplePendingApp}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText(/Failed to load platform configuration/)
    ).toBeVisible()
    const submitBtn = screen.getByRole('button', {
      name: 'Approve & Activate Agent',
    })
    expect(submitBtn).toBeDisabled()

    await user.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(modelsSpy).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(submitBtn).toBeEnabled())
  })

  test('parseQuotaFromInput and parsePositiveDecimal enforce strict decimal syntax and reject tiny rounding-to-zero USD', () => {
    expect(parseQuotaFromInput('0.0000001', 'usd', 500000)).toBeNull()
    expect(parseQuotaFromInput('1e5', 'usd', 500000)).toBeNull()
    expect(parseQuotaFromInput('0x10', 'quota', 500000)).toBeNull()
    expect(parseQuotaFromInput('+10', 'usd', 500000)).toBeNull()
    expect(parseQuotaFromInput('99999999999999999', 'quota', 500000)).toBeNull()
    expect(parseQuotaFromInput('0', 'usd', 500000)).toBe(0)
    expect(parseQuotaFromInput('12.5', 'usd', 500000)).toBe(6250000)

    expect(parsePositiveDecimal('1e5')).toBeNull()
    expect(parsePositiveDecimal('0x10')).toBeNull()
    expect(parsePositiveDecimal('+1.5')).toBeNull()
    expect(parsePositiveDecimal('0')).toBeNull()
    expect(parsePositiveDecimal('0.75')).toBe(0.75)
  })

  test('ApplyAgentDialog runs real-time availability checks, blocks submit on conflict, validates HTTPS logo URL, and maps 409 field errors', async () => {
    const user = userEvent.setup()
    const checkSpy = vi
      .spyOn(agentApi, 'checkAgentApplicationAvailability')
      .mockImplementation(async (params) => {
        if (params.prefix === 'taken') {
          return {
            prefix: {
              available: false,
              reason: 'TAKEN_BY_AGENT',
              message: 'Subdomain prefix is already in use',
            },
          }
        }
        return {
          prefix: params.prefix
            ? { available: true, reason: 'AVAILABLE' }
            : undefined,
          name: params.name
            ? { available: true, reason: 'AVAILABLE' }
            : undefined,
          brand_name: params.brand_name
            ? { available: true, reason: 'AVAILABLE' }
            : undefined,
        }
      })
    const submitSpy = vi
      .spyOn(agentApi, 'submitAgentApplication')
      .mockResolvedValue({
        ...samplePendingApp,
        desired_name: 'Nebula Studio',
        desired_brand_name: 'Nebula Cloud',
        desired_prefix: 'nebula',
        desired_logo_url: 'https://cdn.example.com/logo.png',
      })

    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <ApplyAgentDialog
          open
          onOpenChange={() => undefined}
          rootDomain='28.al'
          reservedPrefixes={['admin', 'new']}
        />
      </QueryClientProvider>
    )

    const prefixInput = screen.getByLabelText('Desired Subdomain Prefix')
    await user.type(prefixInput, 'taken')
    await user.tab()

    expect(
      await screen.findByText('Subdomain prefix is already in use')
    ).toBeVisible()
    const submitBtn = screen.getByRole('button', {
      name: 'Submit Application',
    })
    expect(submitBtn).toBeDisabled()

    // Fixing prefix clears conflict and re-enables submit.
    await user.clear(prefixInput)
    await user.type(prefixInput, 'nebula')
    await user.tab()
    await waitFor(() => {
      expect(checkSpy).toHaveBeenCalledWith(
        { prefix: 'nebula' },
        expect.any(AbortSignal)
      )
    })
    await waitFor(() => expect(submitBtn).toBeEnabled())

    // Invalid HTTP logo URL blocks submit with inline error.
    const logoInput = screen.getByLabelText('Logo URL (HTTPS, Optional)')
    await user.type(logoInput, 'http://cdn.example.com/logo.png')
    expect(screen.getByText('Logo URL must be a valid HTTPS URL')).toBeVisible()
    expect(submitBtn).toBeDisabled()

    await user.clear(logoInput)
    await user.type(logoInput, 'https://cdn.example.com/logo.png')
    const logoImg = screen.getByAltText('Logo preview')
    expect(logoImg).toBeVisible()
    expect(logoImg).toHaveAttribute('referrerpolicy', 'no-referrer')

    // Fill remaining fields and submit full payload.
    await user.type(screen.getByLabelText('Agent Name'), 'Nebula Studio')
    await user.type(
      screen.getByLabelText('White-Label Brand Name (Optional)'),
      'Nebula Cloud'
    )
    await user.type(
      screen.getByLabelText('Contact Information'),
      'Telegram @nebula'
    )
    await user.click(submitBtn)

    await waitFor(() => {
      expect(submitSpy).toHaveBeenCalledWith({
        desired_name: 'Nebula Studio',
        desired_brand_name: 'Nebula Cloud',
        desired_prefix: 'nebula',
        desired_logo_url: 'https://cdn.example.com/logo.png',
        contact_info: 'Telegram @nebula',
        apply_reason: '',
      })
    })
  })

  test('ApplyAgentDialog disables Submit upfront for reserved prefix, combines blank-brand availability check into 1 request, and invalidates availability cache on 409 conflict', async () => {
    const user = userEvent.setup()
    let prefixCheckCount = 0
    const checkSpy = vi
      .spyOn(agentApi, 'checkAgentApplicationAvailability')
      .mockImplementation(async (params) => {
        if (params.prefix === 'freshprefix') {
          prefixCheckCount += 1
          if (prefixCheckCount === 1) {
            return { prefix: { available: true, reason: 'AVAILABLE' } }
          }
          return {
            prefix: {
              available: false,
              reason: 'TAKEN_BY_PENDING_APPLICATION',
              message:
                'Subdomain prefix is already taken by a pending application',
            },
          }
        }
        return {
          name: params.name
            ? { available: true, reason: 'AVAILABLE' }
            : undefined,
          brand_name: params.brand_name
            ? { available: true, reason: 'AVAILABLE' }
            : undefined,
        }
      })

    const conflict409 = {
      isAxiosError: true,
      response: {
        status: 409,
        data: {
          success: false,
          code: 'AGENT_PREFIX_PENDING_CONFLICT',
          field: 'desired_prefix',
          message: 'Subdomain prefix is already taken by a pending application',
        },
      },
    }
    vi.spyOn(agentApi, 'submitAgentApplication').mockRejectedValueOnce(
      conflict409
    )

    // P2-3: isSafeHttpsUrl rejects credentialed URLs.
    expect(isSafeHttpsUrl('https://user:pass@cdn.example.com/logo.png')).toBe(
      false
    )
    expect(isSafeHttpsUrl('https://cdn.example.com/logo.png')).toBe(true)

    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <ApplyAgentDialog
          open
          onOpenChange={() => undefined}
          rootDomain='28.al'
          reservedPrefixes={['admin', 'new']}
        />
      </QueryClientProvider>
    )

    const submitBtn = screen.getByRole('button', {
      name: 'Submit Application',
    })
    const prefixInput = screen.getByLabelText('Desired Subdomain Prefix')

    // P2-E2E: Reserved prefix disables Submit button upfront.
    await user.type(prefixInput, 'admin')
    expect(screen.getByText('Subdomain prefix is reserved')).toBeVisible()
    expect(submitBtn).toBeDisabled()

    // Switch to valid prefix -> check passes (Available).
    await user.clear(prefixInput)
    await user.type(prefixInput, 'freshprefix')
    await user.tab()
    await waitFor(() => expect(prefixCheckCount).toBe(1))
    await waitFor(() => expect(submitBtn).toBeEnabled())

    // P2-1: Typing Agent Name with blank brand fires ONE combined availability request (name + brand_name).
    const nameInput = screen.getByLabelText('Agent Name')
    await user.type(nameInput, 'Combined Brand Studio')
    await user.tab()
    await waitFor(() => {
      expect(checkSpy).toHaveBeenCalledWith(
        {
          name: 'Combined Brand Studio',
          brand_name: 'Combined Brand Studio',
        },
        expect.any(AbortSignal)
      )
    })
    const brandOnlyCalls = checkSpy.mock.calls.filter(
      ([p]) => Boolean(p.brand_name) && !p.name
    )
    expect(brandOnlyCalls).toHaveLength(0)

    await user.type(
      screen.getByLabelText('Contact Information'),
      'Telegram @fresh'
    )
    await user.click(submitBtn)

    // P1-3 & P2-6: 409 conflict maps inline error, shows alert, AND invalidates cached availability so fresh conflict is fetched!
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent(
      'Subdomain prefix is already taken by a pending application'
    )
    await waitFor(() => expect(prefixCheckCount).toBeGreaterThanOrEqual(2))
    expect(submitBtn).toBeDisabled()
  })

  test('ApplyAgentCard shows submitted distinct brand name and logo URL on pending application', async () => {
    useAuthStore.getState().auth.setUser({
      id: 108,
      username: 'direct_user',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })

    vi.spyOn(agentApi, 'getAgentApplicationEligibility').mockResolvedValue({
      enabled: true,
      eligible: false,
      reason_code: 'PENDING_APPLICATION_EXISTS',
      pending_application_id: 42,
      root_domain: '28.al',
      reserved_prefixes: ['admin'],
      cooldown_hours: 24,
      min_quota: 0,
      min_used_quota: 0,
      require_email: false,
    })
    vi.spyOn(agentApi, 'listMyAgentApplications').mockResolvedValue([
      {
        ...samplePendingApp,
        desired_brand_name: 'Pixel White-Label',
        desired_logo_url: 'https://cdn.example.com/pixel.png',
      },
    ])

    await renderApplyAgentCard()

    expect(await screen.findByText('Pixel Studio')).toBeVisible()
    expect(screen.getByText('Pixel White-Label')).toBeVisible()
    expect(screen.getByText('https://cdn.example.com/pixel.png')).toBeVisible()
  })

  test('AdminAgentApplicationsTab renders conflict badges and ApproveApplicationDialog prefills brand, logo, conflict warnings, and 3-level toggles', async () => {
    const user = userEvent.setup()
    const conflictedApp: AgentApplicationRow = {
      ...samplePendingApp,
      desired_brand_name: 'Pixel White-Label',
      desired_logo_url: 'https://cdn.example.com/pixel.png',
      conflicts: {
        prefix: true,
        name: false,
        brand_name: true,
      },
    }

    vi.spyOn(agentApi, 'listAdminAgentApplications').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      pending_count: 1,
      items: [conflictedApp],
    })
    vi.spyOn(agentApi, 'getAdminReservedPrefixes').mockResolvedValue({
      root_domain: '28.al',
      primary_domain: 'new.28.al',
      builtin: ['admin'],
      env_configured: [],
      merged: ['admin'],
    })
    vi.spyOn(agentApi, 'listPlatformPricingModels').mockResolvedValue([])
    vi.spyOn(agentApi, 'listAdminPlatformGroups').mockResolvedValue(['default'])
    const approveSpy = vi
      .spyOn(agentApi, 'approveAdminAgentApplication')
      .mockResolvedValue({
        application: { ...conflictedApp, status: 'approved' },
        agent: { subdomain_url: 'https://pixel-new.28.al' } as never,
        fund_ledger: null,
      })

    render(
      <QueryClientProvider client={createTestQueryClient()}>
        <AdminAgentApplicationsTab isRoot />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Prefix conflict')).toBeVisible()
    expect(screen.getByText('Brand conflict')).toBeVisible()
    expect(screen.queryByText('Name conflict')).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Approve' }))

    expect(
      await screen.findByText('Existing Agent Conflict Detected')
    ).toBeVisible()
    expect(screen.getByLabelText('White-Label Brand Name')).toHaveValue(
      'Pixel White-Label'
    )
    expect(screen.getByLabelText('Logo URL (HTTPS)')).toHaveValue(
      'https://cdn.example.com/pixel.png'
    )

    // Adjust conflicting prefix and brand -> warning disappears.
    const prefixInput = screen.getByLabelText('Final Subdomain Prefix')
    await user.clear(prefixInput)
    await user.type(prefixInput, 'pixel-new')
    const brandInput = screen.getByLabelText('White-Label Brand Name')
    await user.clear(brandInput)
    await user.type(brandInput, 'Pixel Cloud')
    expect(screen.queryByText('Existing Agent Conflict Detected')).toBeNull()

    // Toggle 3-level controls: disable self online topup, enable sub-agent creation, set max_sub_agents=20.
    await user.click(
      screen.getByRole('switch', { name: 'Allow Agent Online Self-Funding' })
    )
    await user.click(
      screen.getByRole('switch', { name: 'Allow Creating Sub-Agents' })
    )
    const maxSubAgentsInput = screen.getByLabelText('Max Direct Sub-Agents')
    expect(maxSubAgentsInput).toHaveValue(10)
    await user.clear(maxSubAgentsInput)
    await user.type(maxSubAgentsInput, '20')

    await user.click(
      screen.getByRole('button', { name: 'Approve & Activate Agent' })
    )
    await waitFor(() => {
      expect(approveSpy).toHaveBeenCalledWith(
        conflictedApp.id,
        expect.objectContaining({
          brand_name: 'Pixel Cloud',
          subdomain_prefix: 'pixel-new',
          logo_url: 'https://cdn.example.com/pixel.png',
          allow_self_online_topup: false,
          allow_create_sub_agent: 1,
          max_sub_agents: 20,
        })
      )
    })
  })

  test('ApplyAgentCard renders pending order countdown, checkbox-gated abandon dialog, and unlocks apply button after abandon', async () => {
    const user = userEvent.setup()
    useAuthStore.getState().auth.setUser({
      id: 108,
      username: 'direct_user',
      role: ROLE.USER,
      agent_info: { is_agent: false, is_sub_user: false },
    })

    const blockingUntil = Math.floor(Date.now() / 1000) + 185
    const eligSpy = vi
      .spyOn(agentApi, 'getAgentApplicationEligibility')
      .mockResolvedValueOnce({
        enabled: true,
        eligible: false,
        reason_code: 'PENDING_TOP_UP',
        reason:
          'You have recent unpaid top-up orders. Wait for them to expire automatically, or abandon unpaid orders below if you have not paid.',
        pending_orders_blocking_until: blockingUntil,
        pending_top_up_count: 2,
        pending_subscription_order_count: 1,
        can_abandon_pending_orders: true,
        root_domain: '28.al',
        reserved_prefixes: ['admin'],
        cooldown_hours: 24,
        min_quota: 0,
        min_used_quota: 0,
        require_email: false,
      })
      .mockResolvedValue({
        enabled: true,
        eligible: true,
        root_domain: '28.al',
        reserved_prefixes: ['admin'],
        cooldown_hours: 24,
        min_quota: 0,
        min_used_quota: 0,
        require_email: false,
      })

    vi.spyOn(agentApi, 'listMyAgentApplications').mockResolvedValue([])
    const abandonSpy = vi
      .spyOn(agentApi, 'abandonAgentApplicationPendingOrders')
      .mockResolvedValue({
        expired_top_ups: 2,
        expired_subscription_orders: 1,
      })

    await renderApplyAgentCard()

    expect(await screen.findByText('Unpaid Orders Pending')).toBeVisible()
    expect(
      screen.getByText('Pending orders: 2 top-up, 1 subscription')
    ).toBeVisible()
    expect(screen.getByText(/Automatic unlock at/)).toBeVisible()
    expect(screen.getByText(/remaining/)).toBeVisible()

    const abandonTrigger = screen.getByRole('button', {
      name: 'Abandon Unpaid Orders',
    })
    expect(abandonTrigger).toBeEnabled()
    await user.click(abandonTrigger)

    expect(
      await screen.findByText(
        /This will mark 2 pending top-up order\(s\) and 1 pending subscription order\(s\) as expired/
      )
    ).toBeVisible()
    expect(
      screen.getByText(
        /If you have already completed payment via WeChat Pay, Alipay, or bank card, DO NOT confirm/
      )
    ).toBeVisible()

    const confirmBtn = screen.getByRole('button', { name: 'Confirm Abandon' })
    expect(confirmBtn).toBeDisabled()

    const checkbox = screen.getByRole('checkbox', {
      name: /I confirm that I have not paid and agree to expire the pending orders above/,
    })
    await user.click(checkbox)
    expect(confirmBtn).toBeEnabled()

    await user.click(confirmBtn)

    await waitFor(() => {
      expect(abandonSpy).toHaveBeenCalledTimes(1)
    })
    await waitFor(() => {
      expect(eligSpy).toHaveBeenCalledTimes(2)
    })
    expect(
      await screen.findByRole('button', { name: 'Apply to Become an Agent' })
    ).toBeVisible()
  })

  test('ApplyAgentCard hides abandon button when can_abandon_pending_orders is false and auto-refetches eligibility when countdown expires', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      useAuthStore.getState().auth.setUser({
        id: 109,
        username: 'sub_order_user',
        role: ROLE.USER,
        agent_info: { is_agent: false, is_sub_user: false },
      })

      const blockingUntil = Math.floor(Date.now() / 1000) + 2
      const eligSpy = vi
        .spyOn(agentApi, 'getAgentApplicationEligibility')
        .mockResolvedValueOnce({
          enabled: true,
          eligible: false,
          reason_code: 'PENDING_SUBSCRIPTION_ORDER',
          reason:
            'You have recent unpaid subscription orders. Wait for them to expire automatically, or abandon unpaid orders below if you have not paid.',
          pending_orders_blocking_until: blockingUntil,
          pending_top_up_count: 0,
          pending_subscription_order_count: 1,
          can_abandon_pending_orders: false,
          root_domain: '28.al',
          reserved_prefixes: ['admin'],
          cooldown_hours: 24,
          min_quota: 0,
          min_used_quota: 0,
          require_email: false,
        })
        .mockResolvedValue({
          enabled: true,
          eligible: true,
          root_domain: '28.al',
          reserved_prefixes: ['admin'],
          cooldown_hours: 24,
          min_quota: 0,
          min_used_quota: 0,
          require_email: false,
        })
      vi.spyOn(agentApi, 'listMyAgentApplications').mockResolvedValue([])

      await renderApplyAgentCard()

      expect(await screen.findByText('Unpaid Orders Pending')).toBeVisible()
      expect(screen.getByText('Pending subscription orders: 1')).toBeVisible()
      expect(
        screen.queryByRole('button', { name: 'Abandon Unpaid Orders' })
      ).toBeNull()

      await vi.advanceTimersByTimeAsync(2500)

      await waitFor(() => {
        expect(eligSpy).toHaveBeenCalledTimes(2)
      })
      expect(
        await screen.findByRole('button', { name: 'Apply to Become an Agent' })
      ).toBeVisible()
    } finally {
      vi.useRealTimers()
    }
  })

  test('ApplyAgentCard stops 1s interval after countdown expiry and performs bounded clock-skew retries', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const clearIntervalSpy = vi.spyOn(window, 'clearInterval')
      useAuthStore.getState().auth.setUser({
        id: 110,
        username: 'skew_user',
        role: ROLE.USER,
        agent_info: { is_agent: false, is_sub_user: false },
      })

      const blockingUntil = Math.floor(Date.now() / 1000) + 2
      const stillBlockedResp = {
        enabled: true,
        eligible: false,
        reason_code: 'PENDING_TOP_UP',
        reason:
          'You have recent unpaid top-up orders. Wait for them to expire automatically, or abandon unpaid orders below if you have not paid.',
        pending_orders_blocking_until: blockingUntil,
        pending_top_up_count: 1,
        pending_subscription_order_count: 0,
        can_abandon_pending_orders: true,
        root_domain: '28.al',
        reserved_prefixes: ['admin'],
        cooldown_hours: 24,
        min_quota: 0,
        min_used_quota: 0,
        require_email: false,
      }
      const unlockedResp = {
        enabled: true,
        eligible: true,
        root_domain: '28.al',
        reserved_prefixes: ['admin'],
        cooldown_hours: 24,
        min_quota: 0,
        min_used_quota: 0,
        require_email: false,
      }

      // 1st call: initial load (blocked)
      // 2nd call: 0s expiry refetch (clock skew -> still blocked)
      // 3rd call: +3s retry (still blocked)
      // 4th call: +10s retry (server now unlocked!)
      const eligSpy = vi
        .spyOn(agentApi, 'getAgentApplicationEligibility')
        .mockResolvedValueOnce(stillBlockedResp)
        .mockResolvedValueOnce(stillBlockedResp)
        .mockResolvedValueOnce(stillBlockedResp)
        .mockResolvedValue(unlockedResp)
      vi.spyOn(agentApi, 'listMyAgentApplications').mockResolvedValue([])

      await renderApplyAgentCard()
      expect(await screen.findByText('Unpaid Orders Pending')).toBeVisible()
      expect(eligSpy).toHaveBeenCalledTimes(1)

      // Advance past countdown expiry -> triggers 0s refetch AND clears the 1s interval.
      await vi.advanceTimersByTimeAsync(2200)
      await waitFor(() => {
        expect(eligSpy).toHaveBeenCalledTimes(2)
      })
      expect(clearIntervalSpy).toHaveBeenCalled()
      expect(screen.getByText(/Expiring shortly/)).toBeVisible()

      // Advance +3s -> 1st skew retry still blocked.
      await vi.advanceTimersByTimeAsync(3100)
      await waitFor(() => {
        expect(eligSpy).toHaveBeenCalledTimes(3)
      })

      // Advance to +10s -> 2nd skew retry recovers and unlocks Apply button.
      await vi.advanceTimersByTimeAsync(7100)
      await waitFor(() => {
        expect(eligSpy).toHaveBeenCalledTimes(4)
      })
      expect(
        await screen.findByRole('button', { name: 'Apply to Become an Agent' })
      ).toBeVisible()

      // Advancing past +25s must NOT fire another refetch because remaining timeouts were cleared on unlock.
      await vi.advanceTimersByTimeAsync(20000)
      expect(eligSpy).toHaveBeenCalledTimes(4)
    } finally {
      vi.useRealTimers()
    }
  })
})
