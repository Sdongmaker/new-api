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
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { Footer } from '@/components/layout/components/footer'
import { ApiKeysPrimaryButtons } from '@/features/keys/components/api-keys-primary-buttons'
import { ApiKeysProvider } from '@/features/keys/components/api-keys-provider'
import { useSidebarData } from '@/hooks/use-sidebar-data'
import { createAppQueryClient } from '@/lib/query-client'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { AgentFundDialog } from '../admin/agent-fund-dialog'
import * as agentApi from '../api'
import { AgentContactRechargeCard } from '../components/agent-contact-recharge-card'
import { AgentSafeFooter } from '../components/agent-safe-footer'
import { AgentSiteUnavailablePage } from '../components/agent-site-unavailable'
import { ReconcilePanel } from '../components/reconcile-panel'
import { AgentPricingTab } from '../console/pricing-tab'
import type { AdminAgentSummary, AgentReconcileReport } from '../types'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
  useSystemConfigStore.getState().setAgentSiteUnavailable(false)
  useSystemConfigStore.getState().setConfig({
    footerHtml: undefined,
    agentSite: undefined,
  })
})

describe('agent UI isolation, white-label XSS defense, and reconciliation panel', () => {
  test('Footer uses strict AgentSafeFooter on agent subdomains and strips style/iframe', () => {
    const hostileHtml =
      '<style>body{color:red}</style><iframe src="https://evil.example"></iframe>' +
      '<a href="https://alice.28.al/docs">Docs</a>'

    useSystemConfigStore.getState().setConfig({
      footerHtml: hostileHtml,
      agentSite: {
        prefix: 'alice',
        brand_name: 'Alice AI',
        logo_url: 'https://alice.28.al/logo.png',
        footer_html: hostileHtml,
        contact_info: 'support@alice.28.al',
        allow_self_register: true,
        enforce_api_host_isolation: false,
      },
    })

    const queryClient = new QueryClient()
    queryClient.setQueryData(STATUS_QUERY_KEY, {})
    render(
      <QueryClientProvider client={queryClient}>
        <Footer />
      </QueryClientProvider>
    )

    expect(document.querySelector('footer style')).toBeNull()
    expect(document.querySelector('footer iframe')).toBeNull()
    const safeLink = document.querySelector(
      'footer a[href="https://alice.28.al/docs"]'
    )
    expect(safeLink).not.toBeNull()
    expect(safeLink).toHaveAttribute('rel', 'noopener noreferrer')
  })

  test('AgentSafeFooter renders nothing when sanitized content is empty', () => {
    const { container } = render(
      <AgentSafeFooter html='<script>alert(1)</script><style>.x{}</style>' />
    )
    expect(container.firstChild).toBeNull()
  })

  test('AgentContactRechargeCard renders sub-user contact info and dedicated API base URL', () => {
    render(
      <AgentContactRechargeCard
        agentInfo={{
          is_agent: false,
          is_sub_user: true,
          agent_brand_name: 'Alice AI',
          agent_contact_info: 'WeChat: alice_support',
          agent_subdomain_url: 'https://alice.28.al',
          daily_quota_limit: 5000000,
          total_quota_limit: 25000000,
        }}
      />
    )

    expect(screen.getByText('WeChat: alice_support')).toBeVisible()
    expect(screen.getByText('https://alice.28.al/v1')).toBeVisible()
  })

  test('ReconcilePanel displays balanced badge when diff is 0 and warning when non-zero', () => {
    const baseReport: AgentReconcileReport = {
      agent_id: 1,
      agent_user_id: 10,
      platform_net_funded: 10000000,
      agent_online_funded: 0,
      sub_users_online_topup: 0,
      lhs_total: 10000000,
      agent_wallet_quota: 4000000,
      sub_users_wallet_quota: 3000000,
      agent_self_net_consumed: 1000000,
      sub_users_wholesale_consumed: 1500000,
      pending_profit_quota: 500000,
      rhs_total: 10000000,
      diff: 0,
      balanced: true,
      settled_profit_quota: 250000,
      reversed_profit_quota: 0,
      sub_users_retail_consumed: 2000000,
      batch_update_warning: false,
      computed_at: 1700000000,
    }

    const { rerender } = render(<ReconcilePanel report={baseReport} />)
    expect(screen.getByText('Balanced (diff = 0)')).toBeVisible()

    rerender(
      <ReconcilePanel
        report={{
          ...baseReport,
          diff: 50000,
          balanced: false,
          batch_update_warning: true,
        }}
      />
    )
    expect(
      screen.getByText('Non-zero reconciliation difference')
    ).toBeVisible()
    expect(screen.getByText('Batch update mode is enabled')).toBeVisible()
  })

  test('ApiKeysPrimaryButtons prioritizes agent dedicated subdomain API Base URL for sub-users', async () => {
    const user = userEvent.setup()
    useAuthStore.getState().auth.setUser({
      id: 99,
      username: 'sub_customer',
      role: 1,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        agent_subdomain_url: 'https://alice.28.al',
      },
    })

    const queryClient = new QueryClient({
      defaultOptions: { queries: { enabled: false, retry: false } },
    })
    queryClient.setQueryData(STATUS_QUERY_KEY, {
      server_address: 'https://new.28.al',
    })

    render(
      <QueryClientProvider client={queryClient}>
        <ApiKeysProvider>
          <ApiKeysPrimaryButtons />
        </ApiKeysProvider>
      </QueryClientProvider>
    )

    await user.click(screen.getByRole('button', { name: 'API Addresses' }))
    const dialog = await screen.findByRole('dialog', { name: 'API Addresses' })
    const rows = within(dialog).getAllByRole('listitem')
    expect(rows[0]).toHaveTextContent('https://alice.28.al/v1')
  })

  test('ApiKeysPrimaryButtons deduplicates agent subdomain URL and hides primary origin when host isolation is enabled', async () => {
    const user = userEvent.setup()
    useAuthStore.getState().auth.setUser({
      id: 99,
      username: 'sub_customer',
      role: 1,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        agent_subdomain_url: 'https://alice.28.al',
        enforce_api_host_isolation: true,
      },
    })

    const queryClient = new QueryClient({
      defaultOptions: { queries: { enabled: false, retry: false } },
    })
    queryClient.setQueryData(STATUS_QUERY_KEY, {
      server_address: 'https://new.28.al',
      api_info_enabled: true,
      api_info: [
        { id: 1, route: 'Main', url: 'https://new.28.al/v1' },
        { id: 2, route: 'Agent Root', url: 'https://alice.28.al' },
      ],
    })

    render(
      <QueryClientProvider client={queryClient}>
        <ApiKeysProvider>
          <ApiKeysPrimaryButtons />
        </ApiKeysProvider>
      </QueryClientProvider>
    )

    await user.click(screen.getByRole('button', { name: 'API Addresses' }))
    const dialog = await screen.findByRole('dialog', { name: 'API Addresses' })
    const rows = within(dialog).getAllByRole('listitem')
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveTextContent('https://alice.28.al/v1')
    expect(dialog).not.toHaveTextContent('https://new.28.al')
  })

  test('AgentPricingTab blocks saving and renders ErrorState when rules query fails', async () => {
    vi.spyOn(agentApi, 'listAgentPricingTemplates').mockResolvedValue([
      {
        id: 7,
        agent_id: 1,
        name: 'Default Retail',
        description: '',
        default_markup_ratio: '1.2',
        is_default: 1,
        version: 1,
        created_at: 1700000000,
        updated_at: 1700000000,
        bound_sub_users: 2,
        rule_count: 3,
      },
    ])
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValue({
      default_wholesale_ratio: '0.8',
      items: [
        {
          model_name: 'gpt-4o',
          quota_type: 0,
          platform_model_ratio: 1,
          platform_model_price: 0,
          supports_fixed_price: false,
          wholesale_rule_type: 'default',
          wholesale_eff_ratio: '0.8',
        },
      ],
    })
    vi.spyOn(agentApi, 'getAgentPricingTemplateRules').mockRejectedValue(
      new Error('network error')
    )
    const updateSpy = vi.spyOn(agentApi, 'updateAgentPricingTemplateRules')

    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    render(
      <QueryClientProvider client={queryClient}>
        <AgentPricingTab readOnly={false} />
      </QueryClientProvider>
    )

    const saveButton = await screen.findByRole('button', {
      name: 'Save Price Book',
    })
    await waitFor(() => {
      expect(saveButton).toBeDisabled()
    })
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
    expect(updateSpy).not.toHaveBeenCalled()
  })

  test('AgentFundDialog preserves idempotency_key on identical retry and rotates it when amount or action changes', async () => {
    const user = userEvent.setup()
    const capturedKeys: string[] = []
    vi.spyOn(agentApi, 'fundAdminAgent')
      .mockImplementationOnce(async (_id, payload) => {
        capturedKeys.push(payload.idempotency_key)
        throw new Error('temporary failure')
      })
      .mockImplementationOnce(async (_id, payload) => {
        capturedKeys.push(payload.idempotency_key)
        throw new Error('still failing')
      })
      .mockImplementationOnce(async (_id, payload) => {
        capturedKeys.push(payload.idempotency_key)
        return {
          agent: { wallet_quota: 5000000 },
          ledger: {} as never,
          replayed: false,
        }
      })

    const mockAgent: AdminAgentSummary = {
      id: 11,
      user_id: 22,
      code: 'AG0011',
      name: 'Alice',
      status: 1,
      subdomain_prefix: 'alice',
      brand_name: 'Alice AI',
      logo_url: '',
      footer_html: '',
      contact_info: '',
      allow_self_register: 1,
      default_template_id: 0,
      register_welcome_quota: 0,
      enforce_api_host_isolation: 0,
      default_wholesale_ratio: '0.8',
      allowed_models: [],
      allowed_groups: [],
      default_sub_user_group: 'default',
      max_sub_users: 500,
      remark: '',
      created_at: 1700000000,
      updated_at: 1700000000,
      username: 'alice',
      wallet_quota: 10000000,
      initial_wallet_quota: 0,
      initial_used_quota: 0,
      sub_user_count: 1,
      pending_profit_quota: 0,
      settled_profit_quota: 0,
      subdomain_url: 'https://alice.28.al',
    }

    const queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    })

    render(
      <QueryClientProvider client={queryClient}>
        <AgentFundDialog
          open
          onOpenChange={() => undefined}
          agent={mockAgent}
        />
      </QueryClientProvider>
    )

    const amountInput = screen.getByLabelText('Amount')
    await user.type(amountInput, '10')
    await user.click(screen.getByRole('button', { name: 'Confirm Fund' }))
    await waitFor(() => expect(capturedKeys).toHaveLength(1))

    // Retrying with unchanged parameters must reuse the same idempotency_key
    await user.click(screen.getByRole('button', { name: 'Confirm Fund' }))
    await waitFor(() => expect(capturedKeys).toHaveLength(2))
    expect(capturedKeys[1]).toBe(capturedKeys[0])

    // Changing amount rotates the idempotency_key so backend won't return 409 conflict
    await user.clear(amountInput)
    await user.type(amountInput, '20')
    await user.click(screen.getByRole('button', { name: 'Confirm Fund' }))
    await waitFor(() => expect(capturedKeys).toHaveLength(3))
    expect(capturedKeys[2]).not.toBe(capturedKeys[0])
  })

  test('createAppQueryClient marks agentSiteUnavailable without retrying on 404 AGENT_SITE_UNAVAILABLE', async () => {
    const queryClient = createAppQueryClient()
    const unavailableError = {
      response: { status: 404, data: { code: 'AGENT_SITE_UNAVAILABLE' } },
    }
    const queryFn = vi.fn().mockRejectedValue(unavailableError)

    await expect(
      queryClient.fetchQuery({
        queryKey: ['agent-site-unavailable-test'],
        queryFn,
      })
    ).rejects.toEqual(unavailableError)

    expect(queryFn).toHaveBeenCalledTimes(1)
    expect(useSystemConfigStore.getState().agentSiteUnavailable).toBe(true)

    render(<AgentSiteUnavailablePage />)
    expect(screen.getByText('Agent site is unavailable')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
  })

  test('useSidebarData includes Agent Console only for agent accounts', () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'regular_user',
      role: 1,
      agent_info: { is_agent: false, is_sub_user: false },
    })
    const nonAgent = renderHook(() => useSidebarData())
    const nonAgentPersonal = nonAgent.result.current.navGroups.find(
      (g) => g.id === 'personal'
    )
    expect(nonAgentPersonal?.items.map((i) => i.title)).not.toContain(
      'Agent Console'
    )

    useAuthStore.getState().auth.setUser({
      id: 3,
      username: 'agent_owner',
      role: 1,
      agent_info: { is_agent: true, is_sub_user: false, agent_id: 1 },
    })
    const agent = renderHook(() => useSidebarData())
    const agentPersonal = agent.result.current.navGroups.find(
      (g) => g.id === 'personal'
    )
    expect(agentPersonal?.items.map((i) => i.title)).toContain('Agent Console')
  })
})
