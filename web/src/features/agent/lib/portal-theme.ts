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
const WHITE_HEX = '#ffffff'
const DARK_INK_HEX = '#0f172a'
const MAX_PORTAL_URL_LENGTH = 512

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
  }
}

export function isValidHexColor(raw: string): boolean {
  return HEX_COLOR_RE.test(raw.trim())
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
 * Picks either pure white (#ffffff) or deep slate (#0f172a) with higher
 * WCAG 2.1 contrast ratio against the given background color (always >= 4.58:1).
 */
export function pickContrastForeground(
  bgHex: string
): typeof WHITE_HEX | typeof DARK_INK_HEX {
  const whiteContrast = getContrastRatio(bgHex, WHITE_HEX)
  const darkContrast = getContrastRatio(bgHex, DARK_INK_HEX)
  return whiteContrast >= darkContrast ? WHITE_HEX : DARK_INK_HEX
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
    agentSite?.brand_name?.trim() ||
    systemName?.trim() ||
    DEFAULT_SYSTEM_NAME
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
    const host = parsed.hostname.toLowerCase().replace(/\.+$/, '')
    if (!host) return false
    if (
      host === 'localhost' ||
      host.endsWith('.localhost') ||
      host.endsWith('.local')
    ) {
      return false
    }
    if (host.startsWith('[') && host.endsWith(']')) {
      const inner = host.slice(1, -1).toLowerCase()
      if (
        inner === '::' ||
        inner === '::1' ||
        inner.startsWith('fc') ||
        inner.startsWith('fd') ||
        inner.startsWith('fe8') ||
        inner.startsWith('fe9') ||
        inner.startsWith('fea') ||
        inner.startsWith('feb') ||
        inner.startsWith('ff') ||
        inner.startsWith('::ffff:')
      ) {
        return false
      }
      return true
    }
    if (/^\d+\.\d+\.\d+\.\d+$/.test(host)) {
      return !isPrivateOrReservedIpv4(host)
    }
    return host.includes('.')
  } catch {
    return false
  }
}
