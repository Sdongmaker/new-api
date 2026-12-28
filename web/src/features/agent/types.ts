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
export interface SelfAgentInfo {
  is_agent: boolean
  is_sub_user: boolean
  agent_id?: number
  agent_code?: string
  agent_status?: number
  level?: number
  parent_agent_id?: number
  root_agent_id?: number
  parent_prefix?: string
  subdomain_prefix?: string
  subdomain_url?: string
  allow_create_sub_agent?: boolean
  max_sub_agents?: number
  allow_self_online_topup?: boolean
  effective_status?: number
  effective_allow_sub_online_topup?: boolean
  effective_allow_self_online_topup?: boolean
  sub_user_agent_id?: number
  sub_user_status?: number
  daily_quota_limit?: number
  total_quota_limit?: number
  agent_brand_name?: string
  agent_contact_info?: string
  agent_subdomain_prefix?: string
  agent_subdomain_url?: string
  enforce_api_host_isolation?: boolean
  allow_sub_online_topup?: boolean
}

export type AgentPortalColorMode = 'system' | 'light' | 'dark'
export type AgentPortalHomeMode =
  | 'default_branded'
  | 'structured'
  | 'redirect_login'
export type AgentPortalSidebarPreset = 'standard' | 'image_focus' | 'minimal'
export type AgentPortalOptionalSidebarModule =
  | 'playground'
  | 'chat'
  | 'audit'
  | 'midjourney'
  | 'task'
export type AgentPortalScenario = 'general' | 'image' | 'chat'

export interface AgentPortalThemeConfig {
  preset: string
  primary_color: string
  default_color_mode: AgentPortalColorMode
  radius: string
}

export interface AgentPortalBrandingConfig {
  favicon_url: string
  site_title_suffix: string
  login_headline: string
  login_subtitle: string
  docs_url: string
}

export interface AgentPortalHighlight {
  title: string
  description: string
}

export interface AgentPortalPublicContentConfig {
  home_mode: AgentPortalHomeMode
  hero_badge: string
  hero_title: string
  hero_subtitle: string
  highlights: AgentPortalHighlight[]
}

export interface AgentPortalContentConfig extends AgentPortalPublicContentConfig {
  notice_markdown: string
  about_text: string
}

export interface AgentPortalNavConfig {
  show_home?: boolean
  show_pricing?: boolean
  show_rankings?: boolean
  show_docs?: boolean
  show_about?: boolean
  sidebar_preset: AgentPortalSidebarPreset
  hidden_sidebar_modules: AgentPortalOptionalSidebarModule[]
}

export interface AgentPortalAPIGuideConfig {
  preferred_scenario: AgentPortalScenario
  endpoint_label: string
  endpoint_description: string
  recommended_model: string
}

export interface AgentPublicPortalConfig {
  version: number
  theme: AgentPortalThemeConfig
  branding: AgentPortalBrandingConfig
  content: AgentPortalPublicContentConfig
  navigation: AgentPortalNavConfig
  api_guide: AgentPortalAPIGuideConfig
  allow_oauth_login?: boolean
}

export interface AgentPortalConfig {
  version: number
  theme: AgentPortalThemeConfig
  branding: AgentPortalBrandingConfig
  content: AgentPortalContentConfig
  navigation: AgentPortalNavConfig
  api_guide: AgentPortalAPIGuideConfig
  allow_oauth_login?: boolean
}

export interface AgentSiteInfo {
  prefix: string
  brand_name: string
  logo_url: string
  footer_html: string
  contact_info: string
  allow_self_register: boolean
  allow_oauth_login?: boolean
  allow_sub_online_topup?: boolean
  enforce_api_host_isolation: boolean
  portal_config?: AgentPublicPortalConfig
}

export interface AgentPageResponse<T> {
  page: number
  page_size: number
  total: number
  items: T[]
}

export interface AgentRecord {
  id: number
  user_id: number
  code: string
  name: string
  status: number
  level?: number
  parent_agent_id?: number
  root_agent_id?: number
  allow_create_sub_agent?: number
  max_sub_agents?: number
  subdomain_prefix: string
  brand_name: string
  logo_url: string
  footer_html: string
  contact_info: string
  portal_config?: AgentPortalConfig
  default_wholesale_ratio: string
  allowed_models: string[] | null
  allowed_groups: string[] | null
  default_sub_user_group: string
  default_template_id: number
  allow_self_register: number
  allow_sub_online_topup?: boolean
  allow_self_online_topup?: boolean
  enforce_api_host_isolation: number
  register_welcome_quota: number
  max_sub_users: number
  initial_wallet_quota: number
  initial_used_quota: number
  remark: string
  created_at: number
  updated_at: number
}

export interface AdminAgentSummary extends AgentRecord {
  effective_status?: number
  parent_code?: string
  parent_name?: string
  direct_sub_agent_count?: number
  username: string
  wallet_quota: number
  sub_user_count: number
  pending_profit_quota: number
  settled_profit_quota: number
  subdomain_url: string
  inversion_warnings?: AgentPriceInversionWarning[]
}

export interface AdminCreateAgentPayload {
  user_id?: number
  username?: string
  password?: string
  email?: string
  name: string
  subdomain_prefix: string
  brand_name?: string
  logo_url?: string
  footer_html?: string
  contact_info?: string
  default_wholesale_ratio?: string
  allowed_models?: string[]
  allowed_groups?: string[]
  default_sub_user_group?: string
  allow_self_register?: number
  allow_sub_online_topup?: boolean
  allow_self_online_topup?: boolean
  allow_create_sub_agent?: number
  max_sub_agents?: number
  enforce_api_host_isolation?: number
  register_welcome_quota?: number
  max_sub_users?: number
  remark?: string
  reset_portal_config?: boolean
}

export interface AdminUpdateAgentPayload {
  name?: string
  status?: number
  subdomain_prefix?: string
  brand_name?: string
  logo_url?: string
  footer_html?: string
  contact_info?: string
  default_wholesale_ratio?: string
  allowed_models?: string[]
  allowed_groups?: string[]
  default_sub_user_group?: string
  default_template_id?: number
  allow_self_register?: number
  allow_sub_online_topup?: boolean
  allow_self_online_topup?: boolean
  allow_create_sub_agent?: number
  max_sub_agents?: number
  enforce_api_host_isolation?: number
  register_welcome_quota?: number
  max_sub_users?: number
  remark?: string
  reset_portal_config?: boolean
}

export interface AdminFundAgentPayload {
  action: 'fund' | 'deduct'
  amount: number
  idempotency_key: string
  remark: string
}

export interface AgentLedger {
  id: number
  idempotency_key: string
  agent_id: number
  related_agent_id?: number
  related_agent_name?: string
  related_agent_code?: string
  sub_user_id: number
  sub_username?: string
  type: string
  amount: number
  agent_quota_before: number
  agent_quota_after: number
  sub_quota_before: number
  sub_quota_after: number
  operator_user_id: number
  operator_role: string
  ref_id: string
  remark: string
  created_at: number
}

export interface AgentFundResponse {
  ledger: AgentLedger
  replayed: boolean
}

export type AgentPriceRuleType = 'ratio' | 'fixed_price'

export interface AgentPriceRule {
  id: number
  scope: 'wholesale' | 'retail'
  agent_id: number
  template_id: number
  model_name: string
  rule_type: AgentPriceRuleType
  rule_value: string
  enabled: number
  updated_by: number
  created_at: number
  updated_at: number
}

export interface AgentPriceRuleInput {
  model_name: string
  rule_type: AgentPriceRuleType
  rule_value: string
  enabled?: number
}

export interface AgentPriceInversionWarning {
  template_id?: number
  template_name?: string
  child_agent_id?: number
  child_agent_name?: string
  model_name: string
  wholesale_eff: string
  retail_eff: string
}

export interface AdminWholesaleRulesResponse {
  agent_id: number
  default_wholesale_ratio: string
  rules: AgentPriceRule[]
}

export interface AdminSaveWholesaleRulesPayload {
  default_wholesale_ratio?: string
  rules: AgentPriceRuleInput[]
}

export interface AdminSaveWholesaleRulesResponse {
  rules: AgentPriceRule[]
  inversion_warnings: AgentPriceInversionWarning[]
}

export interface AgentReconcileReport {
  agent_id: number
  agent_user_id: number
  level?: number
  platform_net_funded: number
  parent_net_funded?: number
  agent_online_funded: number
  sub_users_online_topup: number
  override_settled_profit?: number
  lhs_total: number
  agent_wallet_quota: number
  sub_users_wallet_quota: number
  net_transferred_to_sub_agents?: number
  agent_self_net_consumed: number
  sub_users_wholesale_consumed: number
  pending_profit_quota: number
  rhs_total: number
  diff: number
  balanced: boolean
  pending_override_profit?: number
  settled_profit_quota: number
  reversed_profit_quota: number
  sub_users_retail_consumed: number
  direct_sub_agent_count?: number
  batch_update_warning: boolean
  computed_at: number
}

export interface AgentTreeReconcileNode {
  agent_id: number
  code: string
  name: string
  level: number
  parent_agent_id: number
  subdomain_prefix: string
  status: number
  effective_status: number
  reconcile: AgentReconcileReport
}

export interface AgentTreeReconcileReport {
  root_agent_id: number
  root_agent_user_id: number
  agent_count: number
  tree_platform_net_funded: number
  tree_agent_online_funded: number
  tree_sub_users_online_topup: number
  lhs_total: number
  tree_agents_wallet_quota: number
  tree_sub_users_wallet_quota: number
  root_agent_self_net_consumed: number
  tree_downstream_wholesale_consumed: number
  tree_pending_profit_quota: number
  rhs_total: number
  diff: number
  balanced: boolean
  tree_settled_profit_quota: number
  tree_reversed_profit_quota: number
  batch_update_warning: boolean
  computed_at: number
  nodes: AgentTreeReconcileNode[]
}

export interface AdminAgentReconcileResponse {
  reconcile: AgentReconcileReport
  recent_ledgers: AgentLedger[]
}

export interface AgentProfitSettleResult {
  settled_records: number
  settled_profit: number
  agents_settled: number
}

export interface ReservedPrefixesResponse {
  root_domain: string
  primary_domain: string
  builtin: string[]
  env_configured: string[]
  merged: string[]
}

export interface AgentAuditLog {
  id: number
  agent_id: number
  actor_user_id: number
  actor_username: string
  actor_role: string
  action: string
  target_type: string
  target_id: string
  ip: string
  user_agent: string
  request_id: string
  before_json: string
  after_json: string
  created_at: number
}

export interface AgentOverviewStats {
  agent_wallet_quota: number
  sub_users_wallet_quota: number
  active_sub_users: number
  total_sub_users: number
  direct_sub_agent_count?: number
  parent_net_funded?: number
  override_settled_profit?: number
  pending_override_profit?: number
  net_transferred_to_sub_agents?: number
  today_retail_quota: number
  today_profit_quota: number
  month_retail_quota: number
  month_profit_quota: number
  pending_profit_quota: number
  settled_profit_quota: number
  reconcile: AgentReconcileReport
}

export interface SubAgentRow {
  id: number
  code: string
  user_id: number
  username: string
  name: string
  brand_name: string
  subdomain_prefix: string
  subdomain_url: string
  contact_info: string
  logo_url: string
  level: number
  status: number
  effective_status: number
  default_wholesale_ratio: string
  allowed_models: string[] | null
  allowed_groups: string[] | null
  default_sub_user_group: string
  max_sub_users: number
  allow_create_sub_agent: number
  max_sub_agents: number
  allow_self_register: number
  allow_sub_online_topup: boolean
  allow_self_online_topup: boolean
  enforce_api_host_isolation: number
  wallet_quota: number
  max_recallable_quota: number
  direct_sub_user_count: number
  direct_sub_agent_count: number
  settled_override_profit: number
  pending_override_profit: number
  remark: string
  created_at: number
  updated_at: number
}

export interface AgentCreateSubAgentPayload {
  username: string
  password: string
  email?: string
  name: string
  brand_name?: string
  subdomain_prefix: string
  contact_info?: string
  logo_url?: string
  default_wholesale_ratio?: string
  allowed_models?: string[]
  allowed_groups?: string[]
  default_sub_user_group?: string
  max_sub_users?: number
  allow_create_sub_agent?: number
  max_sub_agents?: number
  allow_self_register?: number
  allow_sub_online_topup?: boolean
  allow_self_online_topup?: boolean
  enforce_api_host_isolation?: number
  register_welcome_quota?: number
  initial_transfer_quota?: number
  idempotency_key?: string
  remark?: string
}

export interface AgentCreateSubAgentResponse {
  sub_agent: SubAgentRow
  ledger?: AgentLedger | null
}

export interface AgentUpdateSubAgentPayload {
  name?: string
  brand_name?: string
  contact_info?: string
  logo_url?: string
  status?: number
  default_wholesale_ratio?: string
  allowed_models?: string[]
  allowed_groups?: string[]
  default_sub_user_group?: string
  max_sub_users?: number
  allow_create_sub_agent?: number
  max_sub_agents?: number
  allow_sub_online_topup?: boolean
  allow_self_online_topup?: boolean
  enforce_api_host_isolation?: number
  remark?: string
}

export interface AgentUpdateSubAgentResponse extends SubAgentRow {
  has_downstream_inversions?: boolean
  inversion_warnings?: AgentPriceInversionWarning[]
}

export interface SubAgentWholesaleRulesResponse {
  agent_id: number
  default_wholesale_ratio: string
  parent_wholesale_ratio: string
  rules: AgentPriceRule[]
}

export interface SubAgentSaveWholesaleRulesResponse {
  agent_id: number
  default_wholesale_ratio: string
  rules: AgentPriceRule[]
  has_downstream_inversions?: boolean
  inversion_warnings: AgentPriceInversionWarning[]
}

export interface AgentSubUser {
  id: number
  agent_id: number
  user_id: number
  status: number
  source: string
  pricing_template_id: number
  allowed_models: string[] | null
  allowed_groups: string[] | null
  daily_quota_limit: number
  total_quota_limit: number
  remark: string
  created_at: number
  updated_at: number
}

export interface AgentSubUserRow extends AgentSubUser {
  username: string
  display_name: string
  email: string
  user_status: number
  group: string
  quota: number
  used_quota: number
  request_count: number
  max_recallable_quota?: number
}

export interface AgentCreateSubUserPayload {
  username: string
  display_name?: string
  password: string
  email?: string
  pricing_template_id?: number
  allowed_models?: string[]
  allowed_groups?: string[]
  daily_quota_limit?: number
  total_quota_limit?: number
  remark?: string
  initial_transfer_quota?: number
  idempotency_key?: string
}

export interface AgentUpdateSubUserPayload {
  status?: number
  pricing_template_id?: number
  allowed_models?: string[]
  allowed_groups?: string[]
  daily_quota_limit?: number
  total_quota_limit?: number
  remark?: string
}

export interface AgentTransferQuotaPayload {
  amount: number
  idempotency_key: string
  remark: string
}

export interface AgentSubUserLogEntry {
  id: number
  user_id: number
  created_at: number
  type: number
  content: string
  username: string
  token_name: string
  model_name: string
  quota: number
  prompt_tokens: number
  completion_tokens: number
  use_time: number
  is_stream: boolean
  group: string
  other?: string
}

export interface AgentPricingCatalogItem {
  model_name: string
  quota_type: number
  platform_model_price: number
  platform_model_ratio: number
  supports_fixed_price: boolean
  wholesale_eff_ratio: string
  wholesale_rule_type: string
  cost_floor_triggered?: boolean
}

export interface AgentPricingCatalogResponse {
  default_wholesale_ratio: string
  effective_default_wholesale_ratio?: string
  items: AgentPricingCatalogItem[]
}

export interface AgentPricingTemplate {
  id: number
  agent_id: number
  name: string
  description: string
  default_markup_ratio: string
  is_default: number
  version: number
  created_at: number
  updated_at: number
}

export interface AgentPricingTemplateItem extends AgentPricingTemplate {
  bound_sub_users: number
  rule_count: number
}

export interface AgentPricingTemplatePayload {
  name: string
  description?: string
  default_markup_ratio: string
  is_default?: boolean
  version?: number
}

export interface AgentPricingSnapshot {
  agent_id?: number
  sub_user_id?: number
  model_name?: string
  template_id?: number
  template_version?: number
  upstream_group_ratio?: string | number
  wholesale_eff_ratio?: string | number
  retail_eff_ratio?: string | number
  wholesale_final_ratio?: string | number
  retail_final_ratio?: string | number
  wholesale_rule_id?: number
  wholesale_rule_type?: string
  retail_rule_id?: number
  retail_rule_type?: string
  floor_applied?: boolean
}

export interface AgentProfitRecord {
  id: number
  source_event_key: string
  source_log_id: number
  source_request_id: string
  source_task_id: string
  agent_id: number
  source_agent_id?: number
  child_agent_id?: number
  child_agent_name?: string
  child_agent_code?: string
  beneficiary_level?: number
  consume_source?: string
  is_leaf_hop?: number
  sub_user_id: number
  model_name: string
  is_async_task: number
  upstream_group_ratio: string
  wholesale_ratio: string
  retail_ratio: string
  pricing_snapshot: string
  retail_quota: number
  wholesale_quota: number
  profit_quota: number
  status: 'pending' | 'settled' | 'reversed'
  settle_eligible: number
  settle_after: number
  settled_at: number
  settlement_batch_id: string
  ledger_id: number
  reversed_at: number
  reverse_reason: string
  reverse_ledger_id: number
  created_at: number
  updated_at: number
}

export interface AgentSiteConfig {
  agent_id: number
  code?: string
  level?: number
  parent_agent_id?: number
  status?: number
  effective_status?: number
  subdomain_prefix: string
  subdomain_url: string
  api_base_url: string
  brand_name: string
  logo_url: string
  footer_html: string
  contact_info: string
  allow_self_register: number
  allow_sub_online_topup?: boolean
  allow_self_online_topup?: boolean
  effective_allow_sub_online_topup?: boolean
  default_template_id: number
  register_welcome_quota: number
  enforce_api_host_isolation: number
  agent_oauth_enabled?: boolean
  portal_config?: AgentPortalConfig
}

export interface AgentUpdateSiteConfigPayload {
  brand_name?: string
  logo_url?: string
  footer_html?: string
  contact_info?: string
  allow_self_register?: number
  default_template_id?: number
  register_welcome_quota?: number
  enforce_api_host_isolation?: number
  portal_config?: AgentPortalConfig
  reset_portal_config?: boolean
}

export interface PlatformPricingModelOption {
  model_name: string
  quota_type: number
  model_price: number
  model_ratio: number
  billing_mode?: string
}

export type AgentApplicationStatus =
  | 'pending'
  | 'approved'
  | 'rejected'
  | 'withdrawn'

export interface AgentApplication {
  id: number
  user_id: number
  status: AgentApplicationStatus
  desired_name: string
  desired_brand_name?: string
  desired_prefix: string
  desired_logo_url?: string
  contact_info: string
  apply_reason: string
  reviewer_user_id: number
  review_remark: string
  approved_agent_id: number
  reviewed_at: number
  created_at: number
  updated_at: number
}

export interface AgentApplicationConflicts {
  prefix: boolean
  name: boolean
  brand_name: boolean
}

export type AgentApplicationAvailabilityReason =
  | 'AVAILABLE'
  | 'INVALID'
  | 'RESERVED'
  | 'TAKEN_BY_AGENT'
  | 'TAKEN_BY_PENDING_APPLICATION'

export interface FieldAvailabilityResult {
  available: boolean
  reason: AgentApplicationAvailabilityReason
  message?: string
}

export interface AgentApplicationAvailability {
  prefix?: FieldAvailabilityResult
  name?: FieldAvailabilityResult
  brand_name?: FieldAvailabilityResult
}

export interface AgentApplicationRow extends AgentApplication {
  username: string
  display_name: string
  email: string
  user_quota: number
  user_used_quota: number
  user_status: number
  reviewer_username: string
  approved_agent_code: string
  approved_subdomain_url: string
  cooldown_until?: number
  conflicts?: AgentApplicationConflicts
}

export interface AgentApplicationEligibility {
  enabled: boolean
  eligible: boolean
  reason_code?: string
  reason?: string
  cooldown_until?: number
  pending_application_id?: number
  pending_orders_blocking_until?: number
  pending_top_up_count?: number
  pending_subscription_order_count?: number
  can_abandon_pending_orders?: boolean
  root_domain: string
  reserved_prefixes: string[]
  cooldown_hours: number
  min_quota: number
  min_used_quota: number
  require_email: boolean
}

export interface AbandonPendingOrdersResponse {
  expired_top_ups: number
  expired_subscription_orders: number
}

export interface SubmitAgentApplicationPayload {
  desired_name: string
  desired_brand_name?: string
  desired_prefix: string
  desired_logo_url?: string
  contact_info: string
  apply_reason?: string
}

export interface AdminApproveAgentApplicationPayload {
  name: string
  subdomain_prefix: string
  brand_name?: string
  logo_url?: string
  footer_html?: string
  contact_info?: string
  default_wholesale_ratio?: string
  allowed_models?: string[]
  allowed_groups?: string[]
  default_sub_user_group?: string
  allow_self_register?: number
  allow_sub_online_topup?: boolean
  allow_self_online_topup?: boolean
  allow_create_sub_agent?: number
  max_sub_agents?: number
  enforce_api_host_isolation?: number
  register_welcome_quota?: number
  max_sub_users?: number
  remark?: string
  review_remark?: string
  initial_fund_quota?: number
  idempotency_key?: string
}

export interface AdminApproveAgentApplicationResponse {
  application: AgentApplication
  agent: AdminAgentSummary
  fund_ledger?: AgentLedger | null
}

export interface AdminAgentApplicationsPageResponse extends AgentPageResponse<AgentApplicationRow> {
  pending_count: number
}

export interface AdminAgentsPageResponse extends AgentPageResponse<AdminAgentSummary> {
  pending_applications_count?: number
}
