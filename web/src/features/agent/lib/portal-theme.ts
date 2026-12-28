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
import { DEFAULT_LOGO, DEFAULT_SYSTEM_NAME } from '@/lib/constants'
import {
  THEME_PRESET_VALUES,
  THEME_RADIUS_VALUES,
  type ThemePreset,
  type ThemeRadius,
} from '@/lib/theme-customization'

import type {
  AgentPortalColorMode,
  AgentPortalConfig,
  AgentPortalHomeMode,
  AgentPortalOptionalSidebarModule,
  AgentPortalScenario,
  AgentPortalSidebarPreset,
  AgentSiteInfo,
} from '../types'

const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/
const MODEL_NAME_RE = /^[a-zA-Z0-9._:/-]+$/
const DNS_LABEL_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/
const ALPHA_TLD_RE = /^[a-z]{2,63}$/
const PUNYCODE_TLD_RE = /^xn--[a-z0-9][a-z0-9-]{0,57}[a-z0-9]$/
const WHITE_HEX = '#ffffff'
const DARK_INK_HEX = '#0f172a'
const BLACK_HEX = '#000000'
const MAX_PORTAL_URL_LENGTH = 512

const BLOCKED_INTERNAL_SUFFIXES = [
  '.localhost',
  '.local',
  '.internal',
  '.localdomain',
  '.home.arpa',
] as const

/**
 * Light-mode palette overrides used exclusively by AgentPortalPreviewCard when
 * the host console is in dark mode (<html class="dark">) while the preview is
 * toggled to Light, preventing ancestor `.dark [data-theme-preset]` rules from
 * bleeding dark tokens into the Light preview.
 */
export const PRESET_LIGHT_PREVIEW_TOKENS: Readonly<
  Record<string, Record<string, string>>
> = {
  anthropic: {
    '--background': 'oklch(0.984 0.004 95)',
    '--foreground': 'oklch(0.205 0.005 60)',
    '--card': 'oklch(0.945 0.008 92)',
    '--card-foreground': 'oklch(0.205 0.005 60)',
    '--muted': 'oklch(0.94 0.007 92)',
    '--muted-foreground': 'oklch(0.51 0.006 75)',
    '--border': 'oklch(0.895 0.008 92)',
    '--primary': 'oklch(0.685 0.142 38)',
    '--primary-foreground': 'oklch(0.99 0.005 95)',
  },
  'simple-large': {
    '--background': 'oklch(0.99 0 0)',
    '--foreground': 'oklch(0.15 0 0)',
    '--card': 'oklch(1 0 0)',
    '--card-foreground': 'oklch(0.15 0 0)',
    '--muted': 'oklch(0.95 0 0)',
    '--muted-foreground': 'oklch(0.36 0 0)',
    '--border': 'oklch(0.82 0 0)',
    '--primary': 'oklch(0.22 0 0)',
    '--primary-foreground': 'oklch(1 0 0)',
  },
  underground: {
    '--primary': 'oklch(0.5315 0.0694 156.19)',
    '--primary-foreground': 'oklch(1 0 0)',
  },
  'rose-garden': {
    '--primary': 'oklch(0.5827 0.2418 12.23)',
    '--primary-foreground': 'oklch(1 0 0)',
  },
  'lake-view': {
    '--primary': 'oklch(0.765 0.177 163.22)',
    '--primary-foreground': 'oklch(0 0 0)',
  },
  'sunset-glow': {
    '--primary': 'oklch(0.5591 0.1882 25.33)',
    '--primary-foreground': 'oklch(1 0 0)',
  },
  'forest-whisper': {
    '--primary': 'oklch(0.5276 0.1072 182.22)',
    '--primary-foreground': 'oklch(1 0 0)',
  },
  'ocean-breeze': {
    '--primary': 'oklch(0.5461 0.2152 262.88)',
    '--primary-foreground': 'oklch(1 0 0)',
  },
  'lavender-dream': {
    '--primary': 'oklch(0.5709 0.1808 306.89)',
    '--primary-foreground': 'oklch(1 0 0)',
  },
}

export const CONTROLLED_PORTAL_CSS_VARS = [
  '--primary',
  '--primary-foreground',
  '--ring',
  '--sidebar-primary',
  '--sidebar-primary-foreground',
  '--sidebar-ring',
] as const

export const AGENT_PORTAL_COLOR_MODES: readonly AgentPortalColorMode[] = [
  'system',
  'light',
  'dark',
]

export const AGENT_PORTAL_HOME_MODES: readonly AgentPortalHomeMode[] = [
  'default_branded',
  'structured',
  'redirect_login',
]

export const AGENT_PORTAL_SIDEBAR_PRESETS: readonly AgentPortalSidebarPreset[] =
  ['standard', 'image_focus', 'minimal']

export const AGENT_PORTAL_OPTIONAL_SIDEBAR_MODULES: readonly AgentPortalOptionalSidebarModule[] =
  ['playground', 'chat', 'audit', 'midjourney', 'task']

export const AGENT_PORTAL_SCENARIOS: readonly AgentPortalScenario[] = [
  'general',
  'image',
  'chat',
]

const COLOR_MODE_SET = new Set<string>(AGENT_PORTAL_COLOR_MODES)
const HOME_MODE_SET = new Set<string>(AGENT_PORTAL_HOME_MODES)
const SIDEBAR_PRESET_SET = new Set<string>(AGENT_PORTAL_SIDEBAR_PRESETS)
const OPTIONAL_MODULE_SET = new Set<string>(
  AGENT_PORTAL_OPTIONAL_SIDEBAR_MODULES
)
const SCENARIO_SET = new Set<string>(AGENT_PORTAL_SCENARIOS)

export function createDefaultAgentPortalConfig(): AgentPortalConfig {
  return {
    version: 1,
    theme: {
      preset: 'default',
      primary_color: '',
      default_color_mode: 'system',
      radius: 'default',
    },
    branding: {
      favicon_url: '',
      site_title_suffix: '',
      login_headline: '',
      login_subtitle: '',
      docs_url: '',
    },
    content: {
      home_mode: 'default_branded',
      hero_badge: '',
      hero_title: '',
      hero_subtitle: '',
      highlights: [],
      notice_markdown: '',
      about_text: '',
    },
    navigation: {
      show_home: true,
      show_pricing: true,
      show_rankings: false,
      show_docs: true,
      show_about: false,
      sidebar_preset: 'standard',
      hidden_sidebar_modules: [],
    },
    api_guide: {
      preferred_scenario: 'general',
      endpoint_label: '',
      endpoint_description: '',
      recommended_model: '',
    },
    allow_oauth_login: true,
  }
}

export function normalizePortalConfig(
  raw?: Partial<AgentPortalConfig> | null
): AgentPortalConfig {
  const base = createDefaultAgentPortalConfig()
  if (!raw) return base

  const rawTheme = raw.theme
  const preset =
    rawTheme?.preset && THEME_PRESET_VALUES.has(rawTheme.preset as ThemePreset)
      ? rawTheme.preset
      : base.theme.preset
  const defaultColorMode =
    rawTheme?.default_color_mode &&
    COLOR_MODE_SET.has(rawTheme.default_color_mode)
      ? rawTheme.default_color_mode
      : base.theme.default_color_mode
  const radius =
    rawTheme?.radius && THEME_RADIUS_VALUES.has(rawTheme.radius as ThemeRadius)
      ? rawTheme.radius
      : base.theme.radius
  const primaryColor =
    rawTheme?.primary_color && isValidHexColor(rawTheme.primary_color)
      ? rawTheme.primary_color.toLowerCase()
      : ''

  const rawContent = raw.content
  const homeMode =
    rawContent?.home_mode && HOME_MODE_SET.has(rawContent.home_mode)
      ? rawContent.home_mode
      : base.content.home_mode

  const rawNav = raw.navigation
  const sidebarPreset =
    rawNav?.sidebar_preset && SIDEBAR_PRESET_SET.has(rawNav.sidebar_preset)
      ? rawNav.sidebar_preset
      : base.navigation.sidebar_preset
  const hiddenModules = Array.isArray(rawNav?.hidden_sidebar_modules)
    ? rawNav.hidden_sidebar_modules.filter(
        (m): m is AgentPortalOptionalSidebarModule => OPTIONAL_MODULE_SET.has(m)
      )
    : []

  const rawGuide = raw.api_guide
  const preferredScenario =
    rawGuide?.preferred_scenario &&
    SCENARIO_SET.has(rawGuide.preferred_scenario)
      ? rawGuide.preferred_scenario
      : base.api_guide.preferred_scenario

  return {
    version: 1,
    theme: {
      preset,
      primary_color: primaryColor,
      default_color_mode: defaultColorMode,
      radius,
    },
    branding: {
      favicon_url: raw.branding?.favicon_url ?? '',
      site_title_suffix: raw.branding?.site_title_suffix ?? '',
      login_headline: raw.branding?.login_headline ?? '',
      login_subtitle: raw.branding?.login_subtitle ?? '',
      docs_url: raw.branding?.docs_url ?? '',
    },
    content: {
      home_mode: homeMode,
      hero_badge: rawContent?.hero_badge ?? '',
      hero_title: rawContent?.hero_title ?? '',
      hero_subtitle: rawContent?.hero_subtitle ?? '',
      highlights: Array.isArray(rawContent?.highlights)
        ? rawContent.highlights.slice(0, 4).map((h) => ({
            title: h.title ?? '',
            description: h.description ?? '',
          }))
        : [],
      notice_markdown: rawContent?.notice_markdown ?? '',
      about_text: rawContent?.about_text ?? '',
    },
    navigation: {
      show_home: rawNav?.show_home ?? true,
      show_pricing: rawNav?.show_pricing ?? true,
      show_rankings: rawNav?.show_rankings ?? false,
      show_docs: rawNav?.show_docs ?? true,
      show_about: rawNav?.show_about ?? false,
      sidebar_preset: sidebarPreset,
      hidden_sidebar_modules: [...new Set(hiddenModules)].sort(),
    },
    api_guide: {
      preferred_scenario: preferredScenario,
      endpoint_label: rawGuide?.endpoint_label ?? '',
      endpoint_description: rawGuide?.endpoint_description ?? '',
      recommended_model: rawGuide?.recommended_model ?? '',
    },
    allow_oauth_login: raw.allow_oauth_login ?? true,
  }
}

export function isValidHexColor(raw: string): boolean {
  return HEX_COLOR_RE.test(raw.trim())
}

export function isValidRecommendedModel(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return true
  return trimmed.length <= 100 && MODEL_NAME_RE.test(trimmed)
}

export function parseHexColor(
  hex: string
): { r: number; g: number; b: number } | null {
  const cleaned = hex.trim()
  if (!HEX_COLOR_RE.test(cleaned)) return null
  return {
    r: Number.parseInt(cleaned.slice(1, 3), 16),
    g: Number.parseInt(cleaned.slice(3, 5), 16),
    b: Number.parseInt(cleaned.slice(5, 7), 16),
  }
}

function rgbToHex(r: number, g: number, b: number): string {
  const clamp = (n: number) => Math.max(0, Math.min(255, Math.round(n)))
  return `#${clamp(r).toString(16).padStart(2, '0')}${clamp(g)
    .toString(16)
    .padStart(2, '0')}${clamp(b).toString(16).padStart(2, '0')}`
}

function srgbChannelToLinear(channel255: number): number {
  const s = channel255 / 255
  return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
}

/**
 * WCAG 2.1 relative luminance in [0, 1] for a valid 6-digit hex color.
 */
export function getRelativeLuminance(hex: string): number {
  const rgb = parseHexColor(hex)
  if (!rgb) return 0
  return (
    0.2126 * srgbChannelToLinear(rgb.r) +
    0.7152 * srgbChannelToLinear(rgb.g) +
    0.0722 * srgbChannelToLinear(rgb.b)
  )
}

/**
 * WCAG 2.1 contrast ratio in [1, 21] between two valid 6-digit hex colors.
 */
export function getContrastRatio(hexA: string, hexB: string): number {
  const l1 = getRelativeLuminance(hexA)
  const l2 = getRelativeLuminance(hexB)
  const lighter = Math.max(l1, l2)
  const darker = Math.min(l1, l2)
  return (lighter + 0.05) / (darker + 0.05)
}

/**
 * Lightens ultra-dark primary colors (relative luminance < 0.08) in dark mode
 * so primary buttons and focus rings remain legible against dark surfaces.
 */
export function adjustPrimaryForDarkMode(hex: string): string {
  const rgb = parseHexColor(hex)
  if (!rgb) return hex
  if (getRelativeLuminance(hex) >= 0.08) {
    return hex.toLowerCase()
  }
  let low = 0
  let high = 1
  let best = hex.toLowerCase()
  for (let i = 0; i < 16; i += 1) {
    const mid = (low + high) / 2
    const candidate = rgbToHex(
      rgb.r + (255 - rgb.r) * mid,
      rgb.g + (255 - rgb.g) * mid,
      rgb.b + (255 - rgb.b) * mid
    )
    if (getRelativeLuminance(candidate) >= 0.14) {
      best = candidate
      high = mid
    } else {
      low = mid
    }
  }
  return best
}

/**
 * Picks pure white (#ffffff), deep slate (#0f172a), or pure black (#000000)
 * guaranteeing WCAG 2.1 AA contrast >= 4.5:1 across all 24-bit RGB colors
 * (fallback to #000000 resolves the ~4.23-4.5 mid-tone crossover band).
 */
export function pickContrastForeground(
  bgHex: string
): typeof WHITE_HEX | typeof DARK_INK_HEX | typeof BLACK_HEX {
  const whiteContrast = getContrastRatio(bgHex, WHITE_HEX)
  const darkContrast = getContrastRatio(bgHex, DARK_INK_HEX)
  if (Math.max(whiteContrast, darkContrast) >= 4.5) {
    return whiteContrast >= darkContrast ? WHITE_HEX : DARK_INK_HEX
  }
  const blackContrast = getContrastRatio(bgHex, BLACK_HEX)
  return blackContrast >= whiteContrast ? BLACK_HEX : WHITE_HEX
}

/**
 * Computes the 6 controlled CSS variables for an agent's custom primary color.
 * Returns null if primaryColor is empty or invalid.
 */
export function buildPrimaryColorVariables(
  primaryColor: string,
  isDark: boolean
): Record<(typeof CONTROLLED_PORTAL_CSS_VARS)[number], string> | null {
  const cleaned = primaryColor.trim()
  if (!isValidHexColor(cleaned)) return null
  const effectivePrimary = isDark
    ? adjustPrimaryForDarkMode(cleaned)
    : cleaned.toLowerCase()
  const fg = pickContrastForeground(effectivePrimary)
  return {
    '--primary': effectivePrimary,
    '--primary-foreground': fg,
    '--ring': effectivePrimary,
    '--sidebar-primary': effectivePrimary,
    '--sidebar-primary-foreground': fg,
    '--sidebar-ring': effectivePrimary,
  }
}

export function resolvePortalDocumentTitle(
  systemName?: string | null,
  agentSite?: AgentSiteInfo | null
): string {
  const brand =
    agentSite?.brand_name?.trim() || systemName?.trim() || DEFAULT_SYSTEM_NAME
  const suffix = agentSite?.portal_config?.branding?.site_title_suffix?.trim()
  if (agentSite && suffix) {
    return `${brand} - ${suffix}`
  }
  return brand
}

export function resolvePortalFavicon(
  logo?: string | null,
  agentSite?: AgentSiteInfo | null
): string {
  const customFavicon = agentSite?.portal_config?.branding?.favicon_url?.trim()
  if (customFavicon && validateHttpsPortalUrl(customFavicon)) {
    return customFavicon
  }
  const siteLogo = agentSite?.logo_url?.trim()
  if (siteLogo) return siteLogo
  const fallbackLogo = logo?.trim()
  return fallbackLogo || DEFAULT_LOGO
}

function isPrivateOrReservedIpv4(host: string): boolean {
  const parts = host.split('.')
  if (parts.length !== 4) return false
  const nums = parts.map((p) => (/^\d+$/.test(p) ? Number(p) : -1))
  if (nums.some((n) => n < 0 || n > 255)) return false
  const [a, b, c] = nums
  if (a === 0 || a === 10 || a === 127 || a >= 224) return true
  if (a === 100 && b >= 64 && b <= 127) return true
  if (a === 169 && b === 254) return true
  if (a === 172 && b >= 16 && b <= 31) return true
  if (a === 192 && b === 168) return true
  if (a === 192 && b === 0 && (c === 0 || c === 2)) return true
  if (a === 198 && (b === 18 || b === 19)) return true
  if (a === 198 && b === 51 && c === 100) return true
  if (a === 203 && b === 0 && c === 113) return true
  return false
}

function isValidPublicDnsHostname(host: string): boolean {
  if (!host || host.length > 253) return false
  const labels = host.split('.')
  if (labels.length < 2) return false
  for (const label of labels) {
    if (!DNS_LABEL_RE.test(label)) return false
  }
  const tld = labels.at(-1) ?? ''
  return ALPHA_TLD_RE.test(tld) || PUNYCODE_TLD_RE.test(tld)
}

export function validateHttpsPortalUrl(raw: string): boolean {
  // Reject any ASCII control characters.
  for (let i = 0; i < raw.length; i += 1) {
    const code = raw.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return false
  }
  const trimmed = raw.trim()
  if (!trimmed) return true
  if (trimmed.length > MAX_PORTAL_URL_LENGTH) return false
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'https:') return false
    if (parsed.username || parsed.password) return false
    // Reject percent-encoded zone IDs or characters in the host portion.
    if (parsed.host.includes('%') || parsed.hostname.includes('%')) return false
    const host = parsed.hostname.toLowerCase().replace(/\.+$/, '')
    if (!host || host === 'localhost') return false
    for (const suffix of BLOCKED_INTERNAL_SUFFIXES) {
      if (host.endsWith(suffix)) return false
    }
    if (host.startsWith('[') && host.endsWith(']')) {
      const inner = host.slice(1, -1).toLowerCase()
      if (
        inner.includes('%') ||
        inner === '::' ||
        inner === '::1' ||
        inner.startsWith('fc') ||
        inner.startsWith('fd') ||
        inner.startsWith('fe8') ||
        inner.startsWith('fe9') ||
        inner.startsWith('fea') ||
        inner.startsWith('feb') ||
        inner.startsWith('ff') ||
        inner.startsWith('::ffff:') ||
        inner.startsWith('64:ff9b::') ||
        inner.startsWith('100::') ||
        inner.startsWith('2001:db8:')
      ) {
        return false
      }
      return true
    }
    if (/^\d+\.\d+\.\d+\.\d+$/.test(host)) {
      return !isPrivateOrReservedIpv4(host)
    }
    return isValidPublicDnsHostname(host)
  } catch {
    return false
  }
}
