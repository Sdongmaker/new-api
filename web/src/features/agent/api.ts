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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  AbandonPendingOrdersResponse,
  AdminAgentApplicationsPageResponse,
  AdminAgentReconcileResponse,
  AdminAgentsPageResponse,
  AdminAgentSummary,
  AdminApproveAgentApplicationPayload,
  AdminApproveAgentApplicationResponse,
  AdminCreateAgentPayload,
  AdminFundAgentPayload,
  AdminSaveWholesaleRulesPayload,
  AdminSaveWholesaleRulesResponse,
  AdminUpdateAgentPayload,
  AdminWholesaleRulesResponse,
  AgentApplication,
  AgentApplicationAvailability,
  AgentApplicationEligibility,
  AgentApplicationRow,
  AgentAuditLog,
  AgentCreateSubAgentPayload,
  AgentCreateSubAgentResponse,
  AgentCreateSubUserPayload,
  AgentFundResponse,
  AgentLedger,
  AgentOverviewStats,
  AgentPageResponse,
  AgentPriceRule,
  AgentPriceRuleInput,
  AgentPricingCatalogResponse,
  AgentPricingTemplate,
  AgentPricingTemplateItem,
  AgentPricingTemplatePayload,
  AgentProfitRecord,
  AgentProfitSettleResult,
  AgentReconcileReport,
  AgentSiteConfig,
  AgentSubUser,
  AgentSubUserLogEntry,
  AgentSubUserRow,
  AgentTransferQuotaPayload,
  AgentTreeReconcileReport,
  AgentUpdateSiteConfigPayload,
  AgentUpdateSubAgentPayload,
  AgentUpdateSubAgentResponse,
  AgentUpdateSubUserPayload,
  PlatformPricingModelOption,
  ReservedPrefixesResponse,
  SubAgentRow,
  SubAgentSaveWholesaleRulesResponse,
  SubAgentWholesaleRulesResponse,
  SubmitAgentApplicationPayload,
} from './types'

export const AGENT_READ_TIMEOUT_MS = 15_000

const AGENT_READ_CONFIG = { timeout: AGENT_READ_TIMEOUT_MS } as const

function unwrapData<T>(payload: {
  success?: boolean
  message?: string
  data?: T
}): T {
  const checked = requireServerSuccess(payload)
  return checked.data as T
}

function normalizePage<T>(
  raw: Partial<AgentPageResponse<T>> | null | undefined
): AgentPageResponse<T> {
  return {
    page: raw?.page ?? 1,
    page_size: raw?.page_size ?? 20,
    total: raw?.total ?? 0,
    items: Array.isArray(raw?.items) ? raw.items : [],
  }
}

// ============================================================================
// Platform Admin Agent APIs (/api/admin/agents/*)
// ============================================================================

export async function listAdminAgents(params: {
  p?: number
  page_size?: number
  status?: number
  level?: number
  parent_agent_id?: number
  root_agent_id?: number
  keyword?: string
}): Promise<AdminAgentsPageResponse> {
  const res = await api.get('/api/admin/agents', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  const raw = unwrapData<Partial<AdminAgentsPageResponse>>(res.data)
  return {
    ...normalizePage(raw),
    pending_applications_count:
      typeof raw?.pending_applications_count === 'number'
        ? raw.pending_applications_count
        : undefined,
  }
}

export async function getAdminAgent(id: number): Promise<AdminAgentSummary> {
  const res = await api.get(`/api/admin/agents/${id}`, AGENT_READ_CONFIG)
  return unwrapData<AdminAgentSummary>(res.data)
}

export async function createAdminAgent(
  payload: AdminCreateAgentPayload
): Promise<AdminAgentSummary> {
  const res = await api.post('/api/admin/agents', payload)
  return unwrapData<AdminAgentSummary>(res.data)
}

export async function updateAdminAgent(
  id: number,
  payload: AdminUpdateAgentPayload
): Promise<AdminAgentSummary> {
  const res = await api.put(`/api/admin/agents/${id}`, payload)
  return unwrapData<AdminAgentSummary>(res.data)
}

export async function fundAdminAgent(
  id: number,
  payload: AdminFundAgentPayload
): Promise<AgentFundResponse> {
  const res = await api.post(`/api/admin/agents/${id}/fund`, payload)
  return unwrapData<AgentFundResponse>(res.data)
}

export async function getAdminWholesaleRules(
  id: number
): Promise<AdminWholesaleRulesResponse> {
  const res = await api.get(
    `/api/admin/agents/${id}/wholesale-rules`,
    AGENT_READ_CONFIG
  )
  const data = unwrapData<AdminWholesaleRulesResponse>(res.data)
  return {
    agent_id: data.agent_id,
    default_wholesale_ratio: data.default_wholesale_ratio,
    rules: Array.isArray(data.rules) ? data.rules : [],
  }
}

export async function updateAdminWholesaleRules(
  id: number,
  payload: AdminSaveWholesaleRulesPayload
): Promise<AdminSaveWholesaleRulesResponse> {
  const res = await api.put(`/api/admin/agents/${id}/wholesale-rules`, payload)
  const data = unwrapData<AdminSaveWholesaleRulesResponse>(res.data)
  return {
    rules: Array.isArray(data.rules) ? data.rules : [],
    inversion_warnings: Array.isArray(data.inversion_warnings)
      ? data.inversion_warnings
      : [],
  }
}

export async function getAdminAgentReconcile(
  id: number
): Promise<AdminAgentReconcileResponse> {
  const res = await api.get(
    `/api/admin/agents/${id}/reconcile`,
    AGENT_READ_CONFIG
  )
  const data = unwrapData<AdminAgentReconcileResponse>(res.data)
  return {
    reconcile: data.reconcile,
    recent_ledgers: Array.isArray(data.recent_ledgers)
      ? data.recent_ledgers
      : [],
  }
}

export async function getAdminAgentTreeReconcile(
  id: number
): Promise<AgentTreeReconcileReport> {
  const res = await api.get(
    `/api/admin/agents/${id}/reconcile-tree`,
    AGENT_READ_CONFIG
  )
  const data = unwrapData<AgentTreeReconcileReport>(res.data)
  return {
    ...data,
    nodes: Array.isArray(data.nodes) ? data.nodes : [],
  }
}

export async function settleAdminAgentProfitNow(
  id: number
): Promise<AgentProfitSettleResult> {
  const res = await api.post(`/api/admin/agents/${id}/profit/settle-now`)
  return unwrapData<AgentProfitSettleResult>(res.data)
}

export async function getAdminReservedPrefixes(): Promise<ReservedPrefixesResponse> {
  const res = await api.get(
    '/api/admin/agents/reserved-prefixes',
    AGENT_READ_CONFIG
  )
  const data = unwrapData<ReservedPrefixesResponse>(res.data)
  return {
    root_domain: data.root_domain ?? '',
    primary_domain: data.primary_domain ?? '',
    builtin: Array.isArray(data.builtin) ? data.builtin : [],
    env_configured: Array.isArray(data.env_configured)
      ? data.env_configured
      : [],
    merged: Array.isArray(data.merged) ? data.merged : [],
  }
}

export async function listAdminAgentAuditLogs(params: {
  p?: number
  page_size?: number
  agent_id?: number
  action?: string
  start_timestamp?: number
  end_timestamp?: number
}): Promise<AgentPageResponse<AgentAuditLog>> {
  const res = await api.get('/api/admin/agents/audit-logs', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return normalizePage(unwrapData<AgentPageResponse<AgentAuditLog>>(res.data))
}

export async function listPlatformPricingModels(): Promise<
  PlatformPricingModelOption[]
> {
  const res = await api.get('/api/pricing', AGENT_READ_CONFIG)
  const checked = requireServerSuccess(res.data)
  const items = checked?.data
  if (!Array.isArray(items)) return []
  return items
    .filter((item): item is Record<string, unknown> => Boolean(item))
    .map((item) => ({
      model_name: String(item.model_name ?? ''),
      quota_type: Number(item.quota_type ?? 0),
      model_price: Number(item.model_price ?? 0),
      model_ratio: Number(item.model_ratio ?? 0),
      billing_mode:
        typeof item.billing_mode === 'string' ? item.billing_mode : undefined,
    }))
    .filter((item) => item.model_name.length > 0)
}

export async function listAdminPlatformGroups(): Promise<string[]> {
  const res = await api.get('/api/group/', AGENT_READ_CONFIG)
  const checked = requireServerSuccess(res.data)
  const data = checked?.data
  if (Array.isArray(data)) {
    return data.map((g) => String(g)).filter(Boolean)
  }
  return ['default']
}

export async function listAgentUsableGroups(): Promise<string[]> {
  const res = await api.get('/api/user/self/groups', AGENT_READ_CONFIG)
  const checked = requireServerSuccess(res.data)
  const data = checked?.data
  if (data && typeof data === 'object' && !Array.isArray(data)) {
    const groups = Object.keys(data as Record<string, unknown>).filter(
      (g) => g && g !== 'auto'
    )
    return groups.length > 0 ? groups : ['default']
  }
  return ['default']
}

// ============================================================================
// Agent Console APIs (/api/agent/*)
// ============================================================================

export async function getAgentOverview(): Promise<AgentOverviewStats> {
  const res = await api.get('/api/agent/overview', AGENT_READ_CONFIG)
  return unwrapData<AgentOverviewStats>(res.data)
}

export async function getAgentReconcile(): Promise<AgentReconcileReport> {
  const res = await api.get('/api/agent/reconcile', AGENT_READ_CONFIG)
  return unwrapData<AgentReconcileReport>(res.data)
}

export async function listAgentSubUsers(params: {
  p?: number
  page_size?: number
  status?: number
  pricing_template_id?: number
  keyword?: string
}): Promise<AgentPageResponse<AgentSubUserRow>> {
  const res = await api.get('/api/agent/sub-users', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return normalizePage(unwrapData<AgentPageResponse<AgentSubUserRow>>(res.data))
}

export async function createAgentSubUser(
  payload: AgentCreateSubUserPayload
): Promise<{
  user_id: number
  username: string
  sub_user: AgentSubUser
  ledger?: AgentLedger | null
}> {
  const res = await api.post('/api/agent/sub-users', payload)
  return unwrapData(res.data)
}

export async function updateAgentSubUser(
  userId: number,
  payload: AgentUpdateSubUserPayload
): Promise<AgentSubUser> {
  const res = await api.put(`/api/agent/sub-users/${userId}`, payload)
  return unwrapData<AgentSubUser>(res.data)
}

export async function resetAgentSubUserPassword(
  userId: number,
  password: string
): Promise<void> {
  const res = await api.post(`/api/agent/sub-users/${userId}/reset-password`, {
    password,
  })
  requireServerSuccess(res.data)
}

export async function transferToAgentSubUser(
  userId: number,
  payload: AgentTransferQuotaPayload
): Promise<AgentFundResponse> {
  const res = await api.post(`/api/agent/sub-users/${userId}/transfer`, payload)
  return unwrapData<AgentFundResponse>(res.data)
}

export async function recallFromAgentSubUser(
  userId: number,
  payload: AgentTransferQuotaPayload
): Promise<AgentFundResponse> {
  const res = await api.post(`/api/agent/sub-users/${userId}/recall`, payload)
  return unwrapData<AgentFundResponse>(res.data)
}

export async function listAgentSubUserLogs(
  userId: number,
  params: {
    p?: number
    page_size?: number
    type?: number
    model_name?: string
    start_timestamp?: number
    end_timestamp?: number
  }
): Promise<AgentPageResponse<AgentSubUserLogEntry>> {
  const res = await api.get(`/api/agent/sub-users/${userId}/logs`, {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return normalizePage(
    unwrapData<AgentPageResponse<AgentSubUserLogEntry>>(res.data)
  )
}

export async function getAgentPricingCatalog(): Promise<AgentPricingCatalogResponse> {
  const res = await api.get('/api/agent/pricing/catalog', AGENT_READ_CONFIG)
  const data = unwrapData<AgentPricingCatalogResponse>(res.data)
  return {
    default_wholesale_ratio: data.default_wholesale_ratio ?? '1.000000',
    effective_default_wholesale_ratio: data.effective_default_wholesale_ratio,
    items: Array.isArray(data.items) ? data.items : [],
  }
}

// ============================================================================
// Sub-Agent Management APIs (/api/agent/sub-agents/*)
// ============================================================================

export async function listSubAgents(params: {
  p?: number
  page_size?: number
  status?: number
  keyword?: string
}): Promise<AgentPageResponse<SubAgentRow>> {
  const res = await api.get('/api/agent/sub-agents', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return normalizePage(unwrapData<AgentPageResponse<SubAgentRow>>(res.data))
}

export async function createSubAgent(
  payload: AgentCreateSubAgentPayload
): Promise<AgentCreateSubAgentResponse> {
  const res = await api.post('/api/agent/sub-agents', payload)
  return unwrapData<AgentCreateSubAgentResponse>(res.data)
}

export async function updateSubAgent(
  id: number,
  payload: AgentUpdateSubAgentPayload
): Promise<AgentUpdateSubAgentResponse> {
  const res = await api.put(`/api/agent/sub-agents/${id}`, payload)
  const data = unwrapData<AgentUpdateSubAgentResponse>(res.data)
  return {
    ...data,
    has_downstream_inversions: Boolean(data.has_downstream_inversions),
    inversion_warnings: Array.isArray(data.inversion_warnings)
      ? data.inversion_warnings
      : [],
  }
}

export async function getSubAgentWholesaleRules(
  id: number
): Promise<SubAgentWholesaleRulesResponse> {
  const res = await api.get(
    `/api/agent/sub-agents/${id}/wholesale-rules`,
    AGENT_READ_CONFIG
  )
  const data = unwrapData<SubAgentWholesaleRulesResponse>(res.data)
  return {
    agent_id: data.agent_id,
    default_wholesale_ratio: data.default_wholesale_ratio,
    parent_wholesale_ratio: data.parent_wholesale_ratio ?? '1.000000',
    rules: Array.isArray(data.rules) ? data.rules : [],
  }
}

export async function updateSubAgentWholesaleRules(
  id: number,
  payload: AdminSaveWholesaleRulesPayload
): Promise<SubAgentSaveWholesaleRulesResponse> {
  const res = await api.put(
    `/api/agent/sub-agents/${id}/wholesale-rules`,
    payload
  )
  const data = unwrapData<SubAgentSaveWholesaleRulesResponse>(res.data)
  return {
    agent_id: data.agent_id,
    default_wholesale_ratio: data.default_wholesale_ratio,
    rules: Array.isArray(data.rules) ? data.rules : [],
    has_downstream_inversions: Boolean(data.has_downstream_inversions),
    inversion_warnings: Array.isArray(data.inversion_warnings)
      ? data.inversion_warnings
      : [],
  }
}

export async function transferSubAgentQuota(
  id: number,
  payload: AgentTransferQuotaPayload
): Promise<AgentFundResponse> {
  const res = await api.post(`/api/agent/sub-agents/${id}/transfer`, payload)
  return unwrapData<AgentFundResponse>(res.data)
}

export async function recallSubAgentQuota(
  id: number,
  payload: AgentTransferQuotaPayload
): Promise<AgentFundResponse> {
  const res = await api.post(`/api/agent/sub-agents/${id}/recall`, payload)
  return unwrapData<AgentFundResponse>(res.data)
}

export async function getSubAgentReconcile(
  id: number
): Promise<AgentReconcileReport> {
  const res = await api.get(
    `/api/agent/sub-agents/${id}/reconcile`,
    AGENT_READ_CONFIG
  )
  return unwrapData<AgentReconcileReport>(res.data)
}

export async function listAgentPricingTemplates(): Promise<
  AgentPricingTemplateItem[]
> {
  const res = await api.get('/api/agent/pricing/templates', AGENT_READ_CONFIG)
  const data = unwrapData<AgentPricingTemplateItem[]>(res.data)
  return Array.isArray(data) ? data : []
}

export async function createAgentPricingTemplate(
  payload: AgentPricingTemplatePayload
): Promise<AgentPricingTemplate> {
  const res = await api.post('/api/agent/pricing/templates', payload)
  return unwrapData<AgentPricingTemplate>(res.data)
}

export async function updateAgentPricingTemplate(
  id: number,
  payload: AgentPricingTemplatePayload
): Promise<AgentPricingTemplate> {
  const res = await api.put(`/api/agent/pricing/templates/${id}`, payload)
  return unwrapData<AgentPricingTemplate>(res.data)
}

export async function deleteAgentPricingTemplate(id: number): Promise<void> {
  const res = await api.delete(`/api/agent/pricing/templates/${id}`)
  requireServerSuccess(res.data)
}

export async function getAgentPricingTemplateRules(id: number): Promise<{
  template: AgentPricingTemplate
  rules: AgentPriceRule[]
}> {
  const res = await api.get(
    `/api/agent/pricing/templates/${id}/rules`,
    AGENT_READ_CONFIG
  )
  const data = unwrapData<{
    template: AgentPricingTemplate
    rules: AgentPriceRule[]
  }>(res.data)
  return {
    template: data.template,
    rules: Array.isArray(data.rules) ? data.rules : [],
  }
}

export async function updateAgentPricingTemplateRules(
  id: number,
  rules: AgentPriceRuleInput[]
): Promise<{ rules: AgentPriceRule[] }> {
  const res = await api.put(`/api/agent/pricing/templates/${id}/rules`, {
    rules,
  })
  const data = unwrapData<{ rules: AgentPriceRule[] }>(res.data)
  return {
    rules: Array.isArray(data.rules) ? data.rules : [],
  }
}

export async function batchBindAgentPricingTemplate(
  id: number,
  subUserIds: number[]
): Promise<{ affected: number }> {
  const res = await api.post(`/api/agent/pricing/templates/${id}/batch-bind`, {
    sub_user_ids: subUserIds,
  })
  return unwrapData<{ affected: number }>(res.data)
}

export async function listAgentLedger(params: {
  p?: number
  page_size?: number
  type?: string
  sub_user_id?: number
  start_timestamp?: number
  end_timestamp?: number
}): Promise<AgentPageResponse<AgentLedger>> {
  const res = await api.get('/api/agent/ledger', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return normalizePage(unwrapData<AgentPageResponse<AgentLedger>>(res.data))
}

export async function listAgentProfits(params: {
  p?: number
  page_size?: number
  status?: string
  sub_user_id?: number
  model_name?: string
  start_timestamp?: number
  end_timestamp?: number
}): Promise<AgentPageResponse<AgentProfitRecord>> {
  const res = await api.get('/api/agent/profits', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return normalizePage(
    unwrapData<AgentPageResponse<AgentProfitRecord>>(res.data)
  )
}

export async function getAgentSiteConfig(): Promise<AgentSiteConfig> {
  const res = await api.get('/api/agent/site-config', AGENT_READ_CONFIG)
  return unwrapData<AgentSiteConfig>(res.data)
}

export async function updateAgentSiteConfig(
  payload: AgentUpdateSiteConfigPayload
): Promise<AgentSiteConfig> {
  const res = await api.put('/api/agent/site-config', payload)
  return unwrapData<AgentSiteConfig>(res.data)
}

export async function listAgentAuditLogs(params: {
  p?: number
  page_size?: number
  action?: string
  start_timestamp?: number
  end_timestamp?: number
}): Promise<AgentPageResponse<AgentAuditLog>> {
  const res = await api.get('/api/agent/audit-logs', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return normalizePage(unwrapData<AgentPageResponse<AgentAuditLog>>(res.data))
}

// ============================================================================
// Self-Service Agent Application APIs
// ============================================================================

export async function getAgentApplicationEligibility(): Promise<AgentApplicationEligibility> {
  const res = await api.get(
    '/api/agent/application/eligibility',
    AGENT_READ_CONFIG
  )
  const data = unwrapData<AgentApplicationEligibility>(res.data)
  return {
    ...data,
    reserved_prefixes: Array.isArray(data.reserved_prefixes)
      ? data.reserved_prefixes
      : [],
  }
}

export async function checkAgentApplicationAvailability(
  params: {
    prefix?: string
    name?: string
    brand_name?: string
  },
  signal?: AbortSignal
): Promise<AgentApplicationAvailability> {
  const query: Record<string, string> = {}
  if (params.prefix?.trim()) query.prefix = params.prefix.trim()
  if (params.name?.trim()) query.name = params.name.trim()
  if (params.brand_name?.trim()) query.brand_name = params.brand_name.trim()
  const res = await api.get('/api/agent/application/check-availability', {
    params: query,
    signal,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  return unwrapData<AgentApplicationAvailability>(res.data) ?? {}
}

export async function listMyAgentApplications(): Promise<
  AgentApplicationRow[]
> {
  const res = await api.get('/api/agent/application/mine', AGENT_READ_CONFIG)
  const data = unwrapData<{ items?: AgentApplicationRow[] }>(res.data)
  return Array.isArray(data?.items) ? data.items : []
}

export async function submitAgentApplication(
  payload: SubmitAgentApplicationPayload
): Promise<AgentApplication> {
  const res = await api.post('/api/agent/application', payload)
  return unwrapData<AgentApplication>(res.data)
}

export async function withdrawAgentApplication(
  id: number
): Promise<AgentApplication> {
  const res = await api.post(`/api/agent/application/${id}/withdraw`)
  return unwrapData<AgentApplication>(res.data)
}

export async function abandonAgentApplicationPendingOrders(): Promise<AbandonPendingOrdersResponse> {
  const res = await api.post('/api/agent/application/abandon-pending-orders', {
    confirm_unpaid: true,
  })
  return unwrapData<AbandonPendingOrdersResponse>(res.data)
}

export async function listAdminAgentApplications(params: {
  p?: number
  page_size?: number
  status?: string
  keyword?: string
}): Promise<AdminAgentApplicationsPageResponse> {
  const res = await api.get('/api/admin/agent-applications', {
    params,
    timeout: AGENT_READ_TIMEOUT_MS,
  })
  const raw = unwrapData<Partial<AdminAgentApplicationsPageResponse>>(res.data)
  return {
    ...normalizePage(raw),
    pending_count: raw?.pending_count ?? 0,
  }
}

export async function approveAdminAgentApplication(
  id: number,
  payload: AdminApproveAgentApplicationPayload
): Promise<AdminApproveAgentApplicationResponse> {
  const res = await api.post(
    `/api/admin/agent-applications/${id}/approve`,
    payload
  )
  return unwrapData<AdminApproveAgentApplicationResponse>(res.data)
}

export async function rejectAdminAgentApplication(
  id: number,
  reviewRemark: string
): Promise<AgentApplication> {
  const res = await api.post(`/api/admin/agent-applications/${id}/reject`, {
    review_remark: reviewRemark,
  })
  return unwrapData<AgentApplication>(res.data)
}
