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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { AgentFormDialog } from '../admin/agent-form-dialog'
import { AdminAgentApplicationsTab } from '../admin/applications-tab'
import { ApproveApplicationDialog } from '../admin/approve-application-dialog'
import { AdminAuditLogsDrawer } from '../admin/audit-logs-drawer'
import { AdminAgentsPage } from '../admin/index'
import { AdminReconcileDrawer } from '../admin/reconcile-drawer'
import { WholesaleRulesDrawer } from '../admin/wholesale-rules-drawer'
import * as agentApi from '../api'
import { AgentAuditLogsTab } from '../console/audit-logs-tab'
import { AgentLedgerTab } from '../console/ledger-tab'
import { AgentPricingTab } from '../console/pricing-tab'
import { AgentProfitsTab } from '../console/profits-tab'
import { AgentSiteConfigTab } from '../console/site-config-tab'
import { SubUserFormDialog } from '../console/sub-user-dialogs'
import { AgentSubUsersTab } from '../console/sub-users-tab'
import { createDefaultAgentPortalConfig } from '../lib/portal-theme'
import type {
  AdminAgentSummary,
  AgentApplicationRow,
  AgentLedger,
  AgentPricingTemplateItem,
  AgentReconcileReport,
  AgentSiteConfig,
} from '../types'

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  })
}

const sampleAgent: AdminAgentSummary = {
  id: 1,
  user_id: 10,
  code: 'AG-10001',
  name: 'Alice Studio',
  status: 1,
  subdomain_prefix: 'alice',
  brand_name: 'Alice Studio',
  logo_url: '',
  footer_html: '',
  contact_info: 'alice@example.com',
  default_wholesale_ratio: '0.800000',
  allowed_models: [],
  allowed_groups: ['default'],
  default_sub_user_group: 'default',
  default_template_id: 1,
  allow_self_register: 1,
  allow_sub_online_topup: true,
  enforce_api_host_isolation: 0,
  register_welcome_quota: 0,
  max_sub_users: 500,
  initial_wallet_quota: 0,
  initial_used_quota: 0,
  remark: '',
  created_at: 1700000000,
  updated_at: 1700000000,
  username: 'alice_agent',
  wallet_quota: 5000000,
  sub_user_count: 2,
  pending_profit_quota: 0,
  settled_profit_quota: 0,
  subdomain_url: 'https://alice.28.al',
}

const sampleTemplate: AgentPricingTemplateItem = {
  id: 1,
  agent_id: 1,
  name: 'Default',
  description: 'Default retail pricing template',
  default_markup_ratio: '1.500000',
  is_default: 1,
  version: 1,
  created_at: 1700000000,
  updated_at: 1700000000,
  bound_sub_users: 2,
  rule_count: 0,
}

const sampleReconcile: AgentReconcileReport = {
  agent_id: 1,
  agent_user_id: 10,
  platform_net_funded: 10000000,
  agent_online_funded: 0,
  sub_users_online_topup: 5000000,
  lhs_total: 15000000,
  agent_wallet_quota: 10000000,
  sub_users_wallet_quota: 5000000,
  agent_self_net_consumed: 0,
  sub_users_wholesale_consumed: 0,
  pending_profit_quota: 0,
  rhs_total: 15000000,
  diff: 0,
  balanced: true,
  settled_profit_quota: 0,
  reversed_profit_quota: 0,
  sub_users_retail_consumed: 0,
  batch_update_warning: false,
  computed_at: 1700000000,
}

const sampleSubOnlineLedger: AgentLedger = {
  id: 99,
  idempotency_key: 'sub_topup:TRADE123',
  agent_id: 1,
  sub_user_id: 3,
  sub_username: 'kehu01',
  type: 'sub_online_topup',
  amount: 5000000,
  agent_quota_before: 0,
  agent_quota_after: 0,
  sub_quota_before: 0,
  sub_quota_after: 5000000,
  operator_user_id: 0,
  operator_role: 'system',
  ref_id: 'TRADE123',
  remark: 'Sub-user online top-up (epay)',
  created_at: 1700000000,
}

describe('PR #6 UAT regressions: Base UI SelectValue labels, RBAC hiding, pricing USD, ledger & reconcile polish', () => {
  test('AdminAgentsPage hides Root write buttons for non-root Admin and renders localized Select labels', async () => {
    vi.spyOn(agentApi, 'listAdminAgents').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleAgent],
    })
    vi.spyOn(agentApi, 'listAdminAgentApplications').mockResolvedValue({
      page: 1,
      page_size: 1,
      total: 0,
      pending_count: 0,
      items: [],
    })

    // Non-root Admin (role = 10)
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'normaladmin',
      role: ROLE.ADMIN,
    })

    const { container } = render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Alice Studio')).toBeVisible()
    // Root-only write buttons MUST be hidden completely (not disabled).
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Fund' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Reset Portal' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Create Agent' })).toBeNull()
    // Read-only actions stay visible.
    expect(screen.getByRole('button', { name: 'Wholesale' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Reconcile' })).toBeVisible()
    // Closed Select trigger renders localized label, NOT raw "all".
    const selectTrigger = container.querySelector('[data-slot="select-trigger"]')
    expect(selectTrigger?.textContent).toContain('All Statuses')
    expect(selectTrigger?.textContent?.trim()).not.toBe('all')
  })

  test('AdminAgentsPage renders More actions menu for Root and AdminAgentApplicationsTab shows localized status & cooldown', async () => {
    vi.spyOn(agentApi, 'listAdminAgents').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleAgent],
    })
    vi.spyOn(agentApi, 'listAdminAgentApplications').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      pending_count: 0,
      items: [
        {
          id: 7,
          user_id: 20,
          status: 'rejected',
          desired_name: 'Rejected Shop',
          desired_prefix: 'rejshop',
          contact_info: 'rej@example.com',
          apply_reason: '',
          reviewer_user_id: 1,
          review_remark: 'Need details',
          approved_agent_id: 0,
          reviewed_at: 1700000000,
          created_at: 1700000000,
          updated_at: 1700000000,
          username: 'bob_user',
          display_name: 'Bob',
          email: '',
          user_quota: 0,
          user_used_quota: 0,
          user_status: 1,
          reviewer_username: 'root',
          approved_agent_code: '',
          approved_subdomain_url: '',
          cooldown_until: Math.floor(Date.now() / 1000) + 3600,
        },
      ],
    })

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })

    const { unmount } = render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAgentsPage />
      </QueryClientProvider>
    )

    expect(await screen.findByText('Alice Studio')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Edit' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Fund' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'More actions' })).toBeVisible()
    unmount()

    const { container } = render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAgentApplicationsTab isRoot />
      </QueryClientProvider>
    )
    expect(await screen.findByText('Rejected Shop')).toBeVisible()
    expect(screen.getByText(/Cooldown until/)).toBeVisible()
    const selectTrigger = container.querySelector('[data-slot="select-trigger"]')
    expect(selectTrigger?.textContent).toContain('All Statuses')
    expect(selectTrigger?.textContent?.trim()).not.toBe('all')
  })

  test('AgentFormDialog & ApproveApplicationDialog render localized Select labels and online top-up switch', async () => {
    vi.spyOn(agentApi, 'getAdminReservedPrefixes').mockResolvedValue({
      root_domain: '28.al',
      primary_domain: 'new.28.al',
      builtin: ['new'],
      env_configured: [],
      merged: ['new'],
    })
    vi.spyOn(agentApi, 'listPlatformPricingModels').mockResolvedValue([])
    vi.spyOn(agentApi, 'listAdminPlatformGroups').mockResolvedValue([
      'default',
      'vip',
    ])

    const { unmount } = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentFormDialog open onOpenChange={vi.fn()} agent={sampleAgent} />
      </QueryClientProvider>
    )

    await screen.findByLabelText('Agent Name')
    const statusTrigger = document.querySelector('[data-slot="select-trigger"]')
    expect(statusTrigger?.textContent).toContain('Active')
    expect(statusTrigger?.textContent?.trim()).not.toBe('1')
    unmount()

    const pendingApp: AgentApplicationRow = {
      id: 9,
      user_id: 30,
      status: 'pending',
      desired_name: 'Nova AI',
      desired_prefix: 'novaai',
      contact_info: 'tg:@nova',
      apply_reason: 'Image API',
      reviewer_user_id: 0,
      review_remark: '',
      approved_agent_id: 0,
      reviewed_at: 0,
      created_at: 1700000000,
      updated_at: 1700000000,
      username: 'nova',
      display_name: 'Nova',
      email: '',
      user_quota: 0,
      user_used_quota: 0,
      user_status: 1,
      reviewer_username: '',
      approved_agent_code: '',
      approved_subdomain_url: '',
    }

    render(
      <QueryClientProvider client={createQueryClient()}>
        <ApproveApplicationDialog
          open
          onOpenChange={vi.fn()}
          application={pendingApp}
        />
      </QueryClientProvider>
    )

    const onlineSwitch = await screen.findByRole('switch', {
      name: 'Allow Customer Online Top-Up',
    })
    expect(onlineSwitch).toHaveAttribute('aria-checked', 'true')
    expect(
      screen.getByText(
        'Confirm agreed wholesale discount rate before approving (1.0 = no discount).'
      )
    ).toBeVisible()
  })

  test('AgentPricingTab displays USD per-call retail price & profit and localized SelectValue labels', async () => {
    vi.spyOn(agentApi, 'listAgentPricingTemplates').mockResolvedValue([
      sampleTemplate,
    ])
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValue({
      default_wholesale_ratio: '0.800000',
      items: [
        {
          model_name: 'imagen-3.0-generate-002',
          quota_type: 1,
          platform_model_price: 0.03,
          platform_model_ratio: 0,
          supports_fixed_price: true,
          wholesale_eff_ratio: '0.800000',
          wholesale_rule_type: 'default',
        },
        {
          model_name: 'gpt-4o-mini',
          quota_type: 0,
          platform_model_price: 0,
          platform_model_ratio: 0.075,
          supports_fixed_price: false,
          wholesale_eff_ratio: '0.800000',
          wholesale_rule_type: 'default',
        },
      ],
    })
    vi.spyOn(agentApi, 'getAgentPricingTemplateRules').mockResolvedValue({
      template: sampleTemplate,
      rules: [],
    })

    const { container } = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentPricingTab readOnly={false} />
      </QueryClientProvider>
    )

    expect(await screen.findByText('imagen-3.0-generate-002')).toBeVisible()
    // 0.03 * 0.8 * 1.5 = $0.036 / call; wholesale = $0.024 -> net profit = +$0.012 / call
    expect(screen.getByText(/\$0\.036/)).toBeVisible()
    expect(screen.getByText(/\+\$0\.012/)).toBeVisible()
    // Token model displays ~$ reference per 1M input tokens
    expect(screen.getByText(/~?\$0\.18/)).toBeVisible()
    // Template card uses dedicated Bound Customers label
    expect(screen.getByText('Bound Customers: 2')).toBeVisible()

    // Every Select trigger displays "Default Markup" rather than raw "default"
    const triggers = container.querySelectorAll('[data-slot="select-trigger"]')
    expect(triggers.length).toBeGreaterThanOrEqual(2)
    for (const trigger of triggers) {
      expect(trigger.textContent).toContain('Default Markup')
      expect(trigger.textContent?.trim()).not.toBe('default')
    }
  })

  test('Console tabs (Ledger, Profits, SubUsers, SubUserForm, SiteConfig, AuditLogs) & Drawers render localized SelectValue labels and formatted ledger rows', async () => {
    const user = userEvent.setup()
    vi.spyOn(agentApi, 'listAgentLedger').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 1,
      items: [sampleSubOnlineLedger],
    })
    vi.spyOn(agentApi, 'listAgentProfits').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 0,
      items: [],
    })
    vi.spyOn(agentApi, 'listAgentPricingTemplates').mockResolvedValue([
      sampleTemplate,
    ])
    vi.spyOn(agentApi, 'listAgentSubUsers').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 0,
      items: [],
    })
    vi.spyOn(agentApi, 'getAgentPricingCatalog').mockResolvedValue({
      default_wholesale_ratio: '0.8',
      items: [],
    })
    vi.spyOn(agentApi, 'listAgentUsableGroups').mockResolvedValue(['default'])
    vi.spyOn(agentApi, 'listAgentAuditLogs').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 0,
      items: [],
    })
    vi.spyOn(agentApi, 'listAdminAgentAuditLogs').mockResolvedValue({
      page: 1,
      page_size: 20,
      total: 0,
      items: [],
    })
    vi.spyOn(agentApi, 'getAdminWholesaleRules').mockResolvedValue({
      agent_id: 1,
      default_wholesale_ratio: '0.8',
      rules: [
        {
          id: 1,
          scope: 'wholesale',
          agent_id: 1,
          template_id: 0,
          model_name: 'imagen-3.0-generate-002',
          rule_type: 'fixed_price',
          rule_value: '0.02',
          enabled: 1,
          updated_by: 1,
          created_at: 1700000000,
          updated_at: 1700000000,
        },
      ],
    })
    vi.spyOn(agentApi, 'listPlatformPricingModels').mockResolvedValue([
      {
        model_name: 'imagen-3.0-generate-002',
        quota_type: 1,
        model_price: 0.03,
        model_ratio: 0,
      },
    ])
    vi.spyOn(agentApi, 'getAdminAgentReconcile').mockResolvedValue({
      reconcile: sampleReconcile,
      recent_ledgers: [sampleSubOnlineLedger],
    })
    const siteCfg: AgentSiteConfig = {
      agent_id: 1,
      code: 'AG-10001',
      status: 1,
      subdomain_prefix: 'alice',
      subdomain_url: 'https://alice.28.al',
      api_base_url: 'https://alice.28.al/v1',
      brand_name: 'Alice Studio',
      logo_url: '',
      footer_html: '',
      contact_info: '',
      allow_self_register: 1,
      default_template_id: 1,
      register_welcome_quota: 0,
      enforce_api_host_isolation: 0,
      portal_config: {
        ...createDefaultAgentPortalConfig(),
        content: {
          ...createDefaultAgentPortalConfig().content,
          home_mode: 'structured',
        },
      },
    }
    vi.spyOn(agentApi, 'getAgentSiteConfig').mockResolvedValue(siteCfg)

    // 1. Ledger tab: localized Select + username (#id) + localized remark + '-' agent balance
    const ledgerRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentLedgerTab />
      </QueryClientProvider>
    )
    expect(await screen.findByText('kehu01')).toBeVisible()
    expect(screen.getByText('Customer online top-up (Epay)')).toBeVisible()
    expect(
      ledgerRender.container.querySelector('[data-slot="select-trigger"]')
        ?.textContent
    ).toContain('All Ledger Types')
    ledgerRender.unmount()

    // 2. AdminReconcileDrawer: sub_online_topup renders '-' instead of '$0 -> $0'
    const reconcileRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminReconcileDrawer
          open
          onOpenChange={vi.fn()}
          agent={sampleAgent}
          canSettle
        />
      </QueryClientProvider>
    )
    expect(
      await screen.findByText('Customer online top-up (Epay)')
    ).toBeVisible()
    expect(screen.queryByText(/\$0.*->.*\$0/)).toBeNull()
    reconcileRender.unmount()

    // 3. Profits tab: localized Select + helpful empty state
    const profitsRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentProfitsTab />
      </QueryClientProvider>
    )
    expect(await screen.findByText('No profit records yet')).toBeVisible()
    expect(
      profitsRender.container.querySelector('[data-slot="select-trigger"]')
        ?.textContent
    ).toContain('All Statuses')
    profitsRender.unmount()

    // 4. SubUsers tab + SubUserFormDialog selects
    const subUsersRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentSubUsersTab readOnly={false} />
      </QueryClientProvider>
    )
    await screen.findByText('No customers found')
    const subTriggers = [
      ...subUsersRender.container.querySelectorAll(
        '[data-slot="select-trigger"]'
      ),
    ].map((el) => el.textContent?.trim())
    expect(subTriggers.slice(0, 2)).toEqual(['All Statuses', 'All Templates'])
    subUsersRender.unmount()

    const subDialogRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <SubUserFormDialog
          open
          onOpenChange={vi.fn()}
          subUser={null}
          templates={[sampleTemplate]}
        />
      </QueryClientProvider>
    )
    await screen.findByLabelText('Username')
    const tplTrigger = document.querySelector('[data-slot="select-trigger"]')
    expect(tplTrigger?.textContent).toContain('Agent Default Template')
    expect(tplTrigger?.textContent?.trim()).not.toBe('0')
    subDialogRender.unmount()

    // 5. WholesaleRulesDrawer select renders "Fixed Price (USD)" instead of "fixed_price"
    const wholesaleRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <WholesaleRulesDrawer
          open
          onOpenChange={vi.fn()}
          agent={sampleAgent}
          canEdit
        />
      </QueryClientProvider>
    )
    expect(await screen.findByText('imagen-3.0-generate-002')).toBeVisible()
    const ruleTrigger = document.querySelector('[data-slot="select-trigger"]')
    expect(ruleTrigger?.textContent).toContain('Fixed Price (USD)')
    expect(ruleTrigger?.textContent?.trim()).not.toBe('fixed_price')
    wholesaleRender.unmount()

    // 6. AgentAuditLogsTab & AdminAuditLogsDrawer selects render "All Actions" and "Change Details"
    const auditTabRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentAuditLogsTab />
      </QueryClientProvider>
    )
    await screen.findByText('No audit logs found')
    expect(
      auditTabRender.container.querySelector('[data-slot="select-trigger"]')
        ?.textContent
    ).toContain('All Actions')
    auditTabRender.unmount()

    const auditDrawerRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <AdminAuditLogsDrawer open onOpenChange={vi.fn()} />
      </QueryClientProvider>
    )
    await screen.findByText('No audit logs found')
    const drawerTrigger = document.querySelector('[data-slot="select-trigger"]')
    expect(drawerTrigger?.textContent).toContain('All Actions')
    auditDrawerRender.unmount()

    // 7. SiteConfigTab: all 6 selects render localized labels (incl. collapsible nav group) + Open My Site link
    const siteRender = render(
      <QueryClientProvider client={createQueryClient()}>
        <AgentSiteConfigTab readOnly={false} />
      </QueryClientProvider>
    )
    expect(await screen.findByText('Open My Site')).toBeVisible()
    // Expand Navigation & API Guide collapsible to check all 6 selects
    await user.click(screen.getByRole('button', { name: 'Configure' }))
    const siteTriggers = [
      ...siteRender.container.querySelectorAll('[data-slot="select-trigger"]'),
    ].map((el) => el.textContent?.trim())
    expect(siteTriggers).toEqual([
      'Default Template (Default)',
      'System',
      'System default',
      'Structured Agent Portal Home',
      'Standard',
      'General',
    ])
    siteRender.unmount()
  })
})
