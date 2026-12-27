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
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import { Wallet } from '@/features/wallet'
import * as walletApi from '@/features/wallet/api'
import * as libApi from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { AgentFormDialog } from '../admin/agent-form-dialog'
import * as agentApi from '../api'
import { ReconcilePanel } from '../components/reconcile-panel'
import { AgentLedgerTab } from '../console/ledger-tab'
import { SubUserQuotaDialog } from '../console/sub-user-dialogs'
import type {
  AdminAgentSummary,
  AgentReconcileReport,
  AgentSubUserRow,
} from '../types'

vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return {
    ...actual,
    Link: (props: { to: string; className?: string; children?: ReactNode }) => (
      <a href={props.to} className={props.className}>
        {props.children}
      </a>
    ),
  }
})

function createQueryClient() {
  const qc = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
  qc.setQueryData(STATUS_QUERY_KEY, {
    price: 1,
    quota_per_unit: 500000,
    quota_display_type: 'USD',
    usd_exchange_rate: 1,
  })
  return qc
}

beforeEach(() => {
  vi.spyOn(libApi, 'getSelf').mockResolvedValue({
    success: true,
    data: {
      id: 42,
      username: 'tester',
      quota: 5000000,
      used_quota: 500000,
      request_count: 10,
      aff_quota: 0,
      aff_history_quota: 0,
      aff_count: 0,
      group: 'default',
    },
  } as never)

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
      amount_options: [10, 50],
      discount: {},
      topup_link: '',
    },
  })

  vi.spyOn(walletApi, 'calculateAmount').mockResolvedValue({
    message: 'success',
    data: '10.00',
  } as never)
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

describe('Agent & sub-user online top-up UI', () => {
  test('sub-user with allow_sub_online_topup=true sees online recharge without redemption/subscription/affiliate cards', async () => {
    useAuthStore.getState().auth.setUser({
      id: 101,
      username: 'sub_enabled',
      role: 1,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        allow_sub_online_topup: true,
        agent_brand_name: 'Alice AI',
        agent_contact_info: 'support@alice.28.al',
        agent_subdomain_url: 'https://alice.28.al',
      },
    })

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <Wallet />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Add Funds')).toBeVisible()
    expect(screen.getByText('Online Top-Up Notice')).toBeVisible()
    expect(screen.getByRole('link', { name: 'View Model Pricing' })).toHaveAttribute(
      'href',
      '/pricing'
    )
    expect(screen.getByText('support@alice.28.al')).toBeVisible()
    expect(screen.queryByText('Have a Code?')).toBeNull()
    expect(screen.queryByPlaceholderText('Enter your redemption code')).toBeNull()
    expect(screen.queryByText('Subscription Plans')).toBeNull()
    expect(screen.queryByText('Affiliate Rewards')).toBeNull()
  })

  test('sub-user with allow_sub_online_topup=false stays on restricted contact wallet', async () => {
    useAuthStore.getState().auth.setUser({
      id: 102,
      username: 'sub_disabled',
      role: 1,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        allow_sub_online_topup: false,
        agent_brand_name: 'Alice AI',
        agent_contact_info: 'WeChat: alice_help',
        agent_subdomain_url: 'https://alice.28.al',
      },
    })

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <Wallet />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Contact Agent to Top Up')).toBeVisible()
    expect(screen.getByText('WeChat: alice_help')).toBeVisible()
    expect(screen.queryByText('Add Funds')).toBeNull()
  })

  test('active agent sees online self-funding wallet without redemption/subscription/affiliate cards', async () => {
    useAuthStore.getState().auth.setUser({
      id: 201,
      username: 'agent_owner',
      role: 1,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 1,
        agent_status: 1,
        subdomain_url: 'https://alice.28.al',
      },
    })

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <Wallet />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Add Funds')).toBeVisible()
    expect(screen.getByText('Agent Online Self-Funding')).toBeVisible()
    expect(screen.queryByText('Have a Code?')).toBeNull()
    expect(screen.queryByText('Subscription Plans')).toBeNull()
    expect(screen.queryByText('Affiliate Rewards')).toBeNull()
    expect(screen.queryByText('Contact Agent to Top Up')).toBeNull()
  })

  test('suspended agent falls back to restricted wallet', async () => {
    useAuthStore.getState().auth.setUser({
      id: 202,
      username: 'agent_suspended',
      role: 1,
      agent_info: {
        is_agent: true,
        is_sub_user: false,
        agent_id: 2,
        agent_status: 2,
        agent_code: 'AG-10002',
      },
    })

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <Wallet />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Agent Prepaid Wallet Pool')).toBeVisible()
    expect(screen.queryByText('Add Funds')).toBeNull()
  })

  test('ReconcilePanel renders plain-language breakdown by default and reveals LHS technical codes on toggle', async () => {
    const user = userEvent.setup()
    const report: AgentReconcileReport = {
      agent_id: 1,
      agent_user_id: 10,
      platform_net_funded: 10000000,
      agent_online_funded: 5000000,
      sub_users_online_topup: 3000000,
      lhs_total: 18000000,
      agent_wallet_quota: 9000000,
      sub_users_wallet_quota: 6000000,
      agent_self_net_consumed: 1000000,
      sub_users_wholesale_consumed: 1500000,
      pending_profit_quota: 500000,
      rhs_total: 18000000,
      diff: 0,
      balanced: true,
      settled_profit_quota: 250000,
      reversed_profit_quota: 0,
      sub_users_retail_consumed: 2000000,
      batch_update_warning: false,
      computed_at: 1700000000,
    }

    render(<ReconcilePanel report={report} />)
    expect(screen.getByText('Accounts Balanced')).toBeVisible()
    expect(screen.queryByText('LHS-1')).toBeNull()
    expect(screen.getAllByText('Agent Online Self-Funding').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Customers Online Top-Up').length).toBeGreaterThan(0)
    expect(screen.getAllByText('Funding Sources Total').length).toBeGreaterThan(0)

    await user.click(screen.getByRole('button', { name: 'Technical Details' }))
    expect(screen.getAllByText('LHS-1').length).toBeGreaterThan(0)
    expect(screen.getAllByText('LHS-2').length).toBeGreaterThan(0)
    expect(screen.getAllByText('LHS-3').length).toBeGreaterThan(0)
  })

  test('SubUserQuotaDialog caps recall at max_recallable_quota and disables submit when exceeded', async () => {
    const user = userEvent.setup()
    const recallSpy = vi.spyOn(agentApi, 'recallFromAgentSubUser')
    const subUser: AgentSubUserRow = {
      id: 1,
      agent_id: 1,
      user_id: 88,
      status: 1,
      source: 'agent_create',
      pricing_template_id: 0,
      allowed_models: [],
      allowed_groups: [],
      daily_quota_limit: 0,
      total_quota_limit: 0,
      remark: '',
      created_at: 1700000000,
      updated_at: 1700000000,
      username: 'mixed_customer',
      display_name: 'Mixed Customer',
      email: '',
      user_status: 1,
      group: 'default',
      quota: 10000000, // $20 total balance ($10 transferred + $10 online top-up)
      used_quota: 0,
      request_count: 0,
      max_recallable_quota: 5000000, // $10 max recallable
    }

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <SubUserQuotaDialog
          open
          onOpenChange={() => undefined}
          subUser={subUser}
          mode='recall'
        />
      </QueryClientProvider>
    )

    expect(screen.getByText('Max Recallable Quota')).toBeVisible()
    expect(
      screen.getByText(
        'Customer online top-up balance cannot be recalled. Maximum recallable quota is capped at net agent transfers.'
      )
    ).toBeVisible()

    const amountInput = screen.getByLabelText('Amount')
    await user.type(amountInput, '12')
    expect(
      screen.getByText('Recall amount exceeds maximum recallable quota')
    ).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Confirm Recall' })
    ).toBeDisabled()
    expect(recallSpy).not.toHaveBeenCalled()

    await user.clear(amountInput)
    await user.type(amountInput, '10')
    expect(
      screen.queryByText('Recall amount exceeds maximum recallable quota')
    ).toBeNull()
    expect(
      screen.getByRole('button', { name: 'Confirm Recall' })
    ).toBeEnabled()
  })

  test('AgentFormDialog defaults Allow Customer Online Top-Up ON for new agents and persists toggled false', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentApi, 'getAdminReservedPrefixes').mockResolvedValue({
      root_domain: '28.al',
      primary_domain: 'new.28.al',
      builtin: ['new', 'api'],
      env_configured: [],
      merged: ['new', 'api'],
    })
    vi.spyOn(agentApi, 'listPlatformPricingModels').mockResolvedValue([])
    vi.spyOn(agentApi, 'listAdminPlatformGroups').mockResolvedValue(['default'])

    const createSpy = vi.spyOn(agentApi, 'createAdminAgent').mockResolvedValue({
      id: 99,
    } as never)

    const queryClient = createQueryClient()
    const { rerender } = render(
      <QueryClientProvider client={queryClient}>
        <AgentFormDialog open onOpenChange={() => undefined} />
      </QueryClientProvider>
    )

    const toggle = screen.getByRole('switch', {
      name: 'Allow Customer Online Top-Up',
    })
    expect(toggle).toHaveAttribute('aria-checked', 'true')

    await user.type(screen.getByLabelText('Username'), 'new_agent')
    await user.type(screen.getByLabelText('Password'), 'StrongPass123!')
    await user.type(screen.getByLabelText('Agent Name'), 'New Agent')
    await user.type(screen.getByLabelText('Subdomain Prefix'), 'newagent')
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-checked', 'false')

    await user.click(screen.getByRole('button', { name: 'Create Agent' }))
    await waitFor(() => expect(createSpy).toHaveBeenCalledTimes(1))
    expect(createSpy.mock.calls[0]?.[0]).toMatchObject({
      allow_sub_online_topup: false,
    })

    // Editing an existing agent with allow_sub_online_topup: false reflects OFF initially
    const existingAgent: AdminAgentSummary = {
      id: 7,
      user_id: 70,
      code: 'AG-10007',
      name: 'Existing Agent',
      status: 1,
      subdomain_prefix: 'existing',
      brand_name: 'Existing',
      logo_url: '',
      footer_html: '',
      contact_info: '',
      default_wholesale_ratio: '0.8',
      allowed_models: [],
      allowed_groups: [],
      default_sub_user_group: 'default',
      default_template_id: 0,
      allow_self_register: 1,
      allow_sub_online_topup: false,
      enforce_api_host_isolation: 0,
      register_welcome_quota: 0,
      max_sub_users: 500,
      initial_wallet_quota: 0,
      initial_used_quota: 0,
      remark: '',
      created_at: 1700000000,
      updated_at: 1700000000,
      username: 'existing_agent',
      wallet_quota: 0,
      sub_user_count: 0,
      pending_profit_quota: 0,
      settled_profit_quota: 0,
      subdomain_url: 'https://existing.28.al',
    }
    rerender(
      <QueryClientProvider client={queryClient}>
        <AgentFormDialog
          open
          onOpenChange={() => undefined}
          agent={existingAgent}
        />
      </QueryClientProvider>
    )
    expect(
      screen.getByRole('switch', { name: 'Allow Customer Online Top-Up' })
    ).toHaveAttribute('aria-checked', 'false')
  })

  test('AgentOnlineWallet renders ErrorState with retry when getSelf fails (P1-2)', async () => {
    const user = userEvent.setup()
    useAuthStore.getState().auth.setUser({
      id: 301,
      username: 'sub_error',
      role: 1,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        allow_sub_online_topup: true,
        agent_contact_info: 'support@alice.28.al',
      },
    })
    const getSelfSpy = vi
      .spyOn(libApi, 'getSelf')
      .mockResolvedValueOnce({
        success: false,
        message: 'Temporary error',
      } as never)
      .mockResolvedValueOnce({
        success: true,
        data: {
          id: 301,
          username: 'sub_error',
          quota: 1000000,
          used_quota: 0,
          request_count: 0,
          aff_quota: 0,
          aff_history_quota: 0,
          aff_count: 0,
          group: 'default',
        },
      } as never)

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <Wallet />
      </QueryClientProvider>
    )

    const retryButton = await screen.findByRole('button', { name: 'Retry' })
    expect(retryButton).toBeVisible()
    await user.click(retryButton)
    await waitFor(() => expect(getSelfSpy).toHaveBeenCalledTimes(2))
  })

  test('AgentOnlineWallet shows agent-safe fallback without redemption/administrator copy when gateways are disabled (P1-2)', async () => {
    vi.spyOn(walletApi, 'getTopupInfo').mockResolvedValue({
      success: true,
      data: {
        enable_online_topup: false,
        enable_stripe_topup: false,
        enable_creem_topup: false,
        enable_waffo_topup: false,
        enable_waffo_pancake_topup: false,
        enable_redemption: false,
        payment_compliance_confirmed: false,
        pay_methods: [],
        min_topup: 1,
        stripe_min_topup: 1,
        amount_options: [],
        discount: {},
        topup_link: '',
      },
    })

    useAuthStore.getState().auth.setUser({
      id: 302,
      username: 'sub_no_gateway',
      role: 1,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        allow_sub_online_topup: true,
        agent_contact_info: 'tg:@alice_agent',
      },
    })

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <Wallet />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText(
        'Online top-up is currently unavailable. Please use the agent contact information below to recharge.'
      )
    ).toBeVisible()
    expect(screen.queryByText(/redemption code/i)).toBeNull()
    expect(screen.queryByText(/contact administrator/i)).toBeNull()
    expect(screen.getByText('tg:@alice_agent')).toBeVisible()
  })

  test('AgentOnlineWallet hides View Model Pricing link when pricing nav module is disabled (P2-3)', async () => {
    useAuthStore.getState().auth.setUser({
      id: 303,
      username: 'sub_no_pricing',
      role: 1,
      agent_info: {
        is_agent: false,
        is_sub_user: true,
        allow_sub_online_topup: true,
      },
    })

    const queryClient = createQueryClient()
    queryClient.setQueryData(STATUS_QUERY_KEY, {
      price: 1,
      quota_per_unit: 500000,
      quota_display_type: 'USD',
      usd_exchange_rate: 1,
      HeaderNavModules: JSON.stringify({ pricing: false }),
    })

    render(
      <QueryClientProvider client={queryClient}>
        <Wallet />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Online Top-Up Notice')).toBeVisible()
    expect(screen.queryByRole('link', { name: 'View Model Pricing' })).toBeNull()
  })

  test('AgentLedgerTab displays "-" in Agent Before -> After column for sub_online_topup rows (P2-2)', async () => {
    vi.spyOn(agentApi, 'listAgentLedger').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [
        {
          id: 10,
          idempotency_key: 'sub_topup:ORDER-1',
          agent_id: 1,
          sub_user_id: 88,
          type: 'sub_online_topup',
          amount: 5000000,
          agent_quota_before: 0,
          agent_quota_after: 0,
          sub_quota_before: 1000000,
          sub_quota_after: 6000000,
          operator_user_id: 0,
          operator_role: 'system',
          ref_id: 'ORDER-1',
          remark: 'Sub-user online top-up (epay)',
          created_at: 1700000000,
        },
      ],
    })

    const queryClient = createQueryClient()
    render(
      <QueryClientProvider client={queryClient}>
        <AgentLedgerTab />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Customer Online Top-Up')).toBeVisible()
    expect(screen.queryByText('$0.00 -> $0.00')).toBeNull()
    expect(screen.getByText('-')).toBeVisible()
  })
})
