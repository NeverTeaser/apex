---
name: Apex Agent Hub
description: Minimalist charcoal-and-hairline operations console inspired by Linear and Vercel for orchestrating cloud agents, sandboxes, and telemetry
colors:
  obsidian-ink: "#09090b"
  charcoal-hover: "#27272a"
  steel-accent: "#334663"
  canvas-ash: "#fafafa"
  panel-white: "#ffffff"
  surface-mist: "#f4f4f5"
  hairline-zinc: "#e4e4e7"
  rule-strong: "#d4d4d8"
  ink-primary: "#09090b"
  ink-secondary: "#52525b"
  ink-muted: "#71717a"
  dark-canvas: "#09090b"
  dark-panel: "#111113"
  dark-elevated: "#18181b"
  dark-border: "#27272a"
  signal-emerald: "#059669"
  signal-amber: "#d97706"
  signal-crimson: "#dc2626"
typography:
  display:
    fontFamily: "-apple-system, BlinkMacSystemFont, Inter, Segoe UI, PingFang SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "2.25rem"
    fontWeight: 700
    lineHeight: 1.15
    letterSpacing: "-0.03em"
  headline:
    fontFamily: "-apple-system, BlinkMacSystemFont, Inter, Segoe UI, PingFang SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "1.5rem"
    fontWeight: 600
    lineHeight: 1.25
    letterSpacing: "-0.025em"
  title:
    fontFamily: "-apple-system, BlinkMacSystemFont, Inter, Segoe UI, PingFang SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "1rem"
    fontWeight: 600
    lineHeight: 1.35
    letterSpacing: "-0.015em"
  body:
    fontFamily: "-apple-system, BlinkMacSystemFont, Inter, Segoe UI, PingFang SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "0.75rem"
    fontWeight: 400
    lineHeight: 1.5
    letterSpacing: "0"
  label:
    fontFamily: "JetBrains Mono, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace"
    fontSize: "0.6875rem"
    fontWeight: 500
    lineHeight: 1.35
    letterSpacing: "0.01em"
rounded:
  control: "6px"
  surface: "8px"
  overlay: "10px"
  pill: "9999px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "14px"
  lg: "20px"
  xl: "28px"
components:
  button-primary:
    backgroundColor: "{colors.obsidian-ink}"
    textColor: "{colors.panel-white}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "6px 12px"
    height: "32px"
  button-primary-hover:
    backgroundColor: "{colors.charcoal-hover}"
  button-secondary:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "6px 12px"
    height: "32px"
  input-field:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "6px 12px"
    height: "32px"
  page-header:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    typography: "{typography.title}"
    padding: "14px 28px"
  stat-card:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    rounded: "{rounded.surface}"
    padding: "14px"
  status-badge:
    backgroundColor: "{colors.surface-mist}"
    textColor: "{colors.ink-secondary}"
    typography: "{typography.label}"
    rounded: "4px"
    padding: "2px 6px"
  command-trigger:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-secondary}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "0px 10px"
    height: "32px"
  empty-state:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    rounded: "{rounded.surface}"
    padding: "40px 24px"
---

# Design System: Apex Agent Hub

## Overview

**Creative North Star: "Obsidian & Hairline"**

Apex Agent Hub is an engineering operations console for managing autonomous cloud agents, sandbox lifecycles, model gateways, and trace telemetry. The visual language follows the restrained architectural minimalism of Linear and Vercel: pure achromatic `zinc` neutrals, crisp `4px` / `6px` / `8px` / `10px` micro-radii, generous `px-8 py-6` whitespace, whisper-light hairlines, borderless transparent Apex brand logo, cardless list views, and monochrome obsidian charcoal primary actions. Color appears only to signal live state or destructive intent—never as decorative chrome.

Every console surface pairs a clean proportional UI sans-serif voice for bilingual navigation and labels with self-hosted `JetBrains Mono` reserved strictly for technical IDs, model slugs, metrics, and code blocks. A full-height `#fafafa` light rail (`#09090b` in dark mode) frames a pure `#ffffff` workspace (`#09090b` in dark mode) and flush `56px` header bar, keeping content dense, calm, and immediately scannable.

**Key Characteristics:**
- Pure neutral `zinc` palette (`#ffffff`, `#fafafa`, `#f4f4f5`, `#e4e4e7`, `#09090b`) across light and dark modes with zero blue-tinted grays or decorative rainbow icons.
- Crisp Linear/Vercel micro-radius scale: `4px` badges/keycaps, `6px` buttons/inputs/nav pills, `8px` panels/popovers, `10px` modals — never bulky `12px+` pills and never jarring `0px` right angles.
- Generous `32px × 24px` (`px-8 py-6`) list-page whitespace with borderless tonal controls, ghost row actions, and whisper-light hairlines instead of heavy box cages or top KPI card rows.
- Thin `1.6px` Lucide stroke weight (`svg.lucide { stroke-width: 1.6; }`) with monochrome neutral icons everywhere.
- Single primary CTA per view: page-level primary actions use high-contrast obsidian `#09090b` (`#f4f4f5` in dark mode), while table row actions stay quiet hairline secondary buttons.
- Inline `6px` semantic status dots paired with plain text instead of stacked pill badges.

## Colors

### Primary & Action
- **Obsidian Ink**, `#09090b`: Primary button fill, active tab underline, active segmented controls, and dark-mode base canvas.
- **Charcoal Hover**, `#27272a`: Primary button hover state in light mode and dark-mode structural hairline border.
- **Steel Accent**, `#334663`: Desaturated slate-steel fallback mapped onto `--color-blue-600` for legacy utility classes so no electric cobalt leaks through.

### Neutral
- **Canvas Ash**, `#fafafa`: Sidebar rail, subtle table headers, and secondary bands mapped to `--surface-subtle` and `--surface-canvas`.
- **Panel White**, `#ffffff`: Elevated light-mode cards, page headers, inputs, and table containers mapped to `--surface-panel`.
- **Surface Mist**, `#f4f4f5`: Neutral badge fills, active nav backgrounds, and segmented control tracks.
- **Hairline Zinc**, `#e4e4e7`: Default light-mode structural divider and card border mapped to `--border-subtle`.
- **Rule Strong**, `#d4d4d8`: Form control borders and hover divider emphasis mapped to `--border-strong`.
- **Ink Primary**, `#09090b`: Primary headings, table keys, and metric numerals mapped to `--text-primary`.
- **Ink Secondary**, `#52525b`: Secondary copy, form labels, and inactive navigation items mapped to `--text-secondary`.
- **Ink Muted**, `#71717a`: Helper text, timestamps, and placeholders mapped to `--text-muted`.
- **Dark Canvas / Panel / Elevated**, `#09090b` / `#111113` / `#18181b`: Layered obsidian dark-mode surfaces separated by `#27272a` 1px borders.

### Semantic Signals
- **Signal Emerald**, `#059669`: Ready/online `6px` status dots, passing health checks, and succeeded deliveries.
- **Signal Amber**, `#d97706`: Pending human approvals, waking instances, and warning callouts.
- **Signal Crimson**, `#dc2626`: Destructive actions, failed runs, and error banners.

### Named Rules
**The One-Primary-CTA Rule.** Render at most one solid obsidian primary button per viewport header. Never repeat solid primary fills down every row of a `DataTable`; row actions use quiet hairline secondary buttons.

**The Monochrome Icon Rule.** All `PageHeader`, sidebar, section-header, and StatCard icons use monochrome `text-zinc-500 dark:text-zinc-400`. Never color-code sections with a rainbow of blue, amber, violet, indigo, and emerald icons.

**The Crisp Hairline Rule.** Separate every panel, header, and table row with 1px `zinc` borders (`#e4e4e7` light / `#27272a` dark). Static containers declare depth once via border plus surface contrast—never via drop shadows.

## Typography

**UI Sans & Mono Data Pairing:** Proportional system UI sans-serif with `PingFang SC`, `Hiragino Sans GB`, and `Microsoft YaHei` carries navigation, headings, buttons, and copy, while self-hosted `JetBrains Mono` via `@fontsource/jetbrains-mono` renders technical identifiers, model slugs, timestamps, code blocks, and keyboard shortcuts. Global `font-variant-numeric: tabular-nums` keeps counts, durations, token totals, and costs vertically aligned.

## Layout & Elevation

- Fixed `248px` full-height `#fafafa` (`#09090b` dark) navigation rail separated by a single `1px` vertical hairline from the workspace.
- Horizontal page padding is `32px` (`px-8`) across headers and content bodies, with `24px` (`py-6`) vertical breathing room on list views.
- Drop shadows appear exclusively on transient floating layers (`Select` menus, `ActionMenu` popovers, `Modal`, `ConfirmDialog`, `Drawer`, `CommandPalette`).

## Shapes

- **Badges, Keycaps & Checkboxes**: `4px` (`rounded-sm`).
- **Buttons, Inputs, Search & Nav Items**: `6px` (`rounded-md`).
- **Panels & Popovers**: `8px` (`rounded-lg`).
- **Modals & Command Palette**: `10px` (`rounded-xl`).
- **Status Dots**: `9999px` (`6px` diameter).

## Do's and Don'ts

### Do:
- **Do** use `PageHeader` with monochrome icons and right-aligned actions on every top-level console page.
- **Do** represent table row health with a `6px` semantic dot + plain label instead of heavy colored pills.
- **Do** keep `JetBrains Mono` and `tabular-nums` uniform across IDs, metrics, counts, and code.
- **Do** preserve `prefers-reduced-motion: reduce` degradation and crisp keyboard focus rings.

### Don't:
- **Don't** place solid primary buttons inside repeating table rows.
- **Don't** add `shadow-xs` or `shadow-2xs` to static bordered cards or standard buttons.
- **Don't** decorate empty states with dotted wallpaper textures or multicolored glow dots.
- **Don't** assign arbitrary decorative hues to section icons or runtime badges.
