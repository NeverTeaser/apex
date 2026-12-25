---
name: Apex Agent Hub
description: Light architectural control console pairing all-white navigation chrome with a soft neutral canvas for orchestrating cloud agents, sandboxes, and telemetry
colors:
  cobalt-signal: "#326ce5"
  cobalt-deep: "#2556c4"
  sky-telemetry: "#63b9f2"
  canvas-slate: "#f7f8fa"
  panel-white: "#ffffff"
  surface-mist: "#f8fafc"
  hairline-slate: "#e2e8f0"
  rule-strong: "#cbd5e1"
  ink-obsidian: "#0f172a"
  ink-slate: "#475569"
  ink-muted: "#64748b"
  obsidian-canvas: "#09090b"
  obsidian-panel: "#18181b"
  obsidian-border: "#27272a"
  signal-emerald: "#059669"
  signal-amber: "#d97706"
  signal-crimson: "#dc2626"
  signal-violet: "#7c3aed"
typography:
  display:
    fontFamily: "-apple-system, BlinkMacSystemFont, Inter, Segoe UI, PingFang SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "2.25rem"
    fontWeight: 700
    lineHeight: 1.15
    letterSpacing: "-0.025em"
  headline:
    fontFamily: "-apple-system, BlinkMacSystemFont, Inter, Segoe UI, PingFang SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "1.5rem"
    fontWeight: 700
    lineHeight: 1.25
    letterSpacing: "-0.02em"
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
  control: "8px"
  surface: "12px"
  overlay: "12px"
  pill: "9999px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "14px"
  lg: "20px"
  xl: "28px"
components:
  button-primary:
    backgroundColor: "{colors.cobalt-signal}"
    textColor: "{colors.panel-white}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "6px 12px"
    height: "32px"
  button-primary-hover:
    backgroundColor: "{colors.cobalt-deep}"
  button-secondary:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-obsidian}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "6px 12px"
    height: "32px"
  input-field:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-obsidian}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "6px 12px"
    height: "32px"
  page-header:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-obsidian}"
    typography: "{typography.title}"
    padding: "14px 28px"
  stat-card:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-obsidian}"
    rounded: "{rounded.surface}"
    padding: "14px"
  status-badge:
    backgroundColor: "{colors.surface-mist}"
    textColor: "{colors.ink-slate}"
    typography: "{typography.label}"
    rounded: "{rounded.control}"
    padding: "2px 6px"
  command-trigger:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-slate}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "0px 10px"
    height: "32px"
  empty-state:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-obsidian}"
    rounded: "{rounded.surface}"
    padding: "40px 24px"
---

# Design System: Apex Agent Hub

## Overview

**Creative North Star: "The Precision Control Deck"**

Apex Agent Hub is an engineering operations console for managing autonomous cloud agents, sandbox lifecycles, model gateways, and trace telemetry. The interface treats every pixel as an instrument panel: dense enough for rapid scanning across dozens of instances, yet calm and structured through strict alignment, crisp 1px hairlines, and predictable hierarchy.

Every console surface pairs a clean proportional UI sans-serif voice for bilingual navigation and labels with self-hosted `JetBrains Mono` reserved strictly for technical IDs, model slugs, metrics, and code blocks. A full-height `#f7f8fa` navigation rail frames a pure white `#ffffff` workspace and `56px` top bar, keeping content scannable and crisp without heavy borders or competing shadows.

**Key Characteristics:**
- Proportional system UI sans-serif typography with `tabular-nums` for Chinese and English labels, paired with `JetBrains Mono` for identifiers, telemetry readouts, and code.
- Clean two-tier corner geometry: `8px` interactive controls and `12px` content cards, tables, and overlays.
- Continuous `#f7f8fa` sidebar rail paired with a pure white `#ffffff` workspace and `56px` top bar, keeping all 14 navigation items visible without scrolling down to `660px` viewport height.
- Fast exponential ease-out micro-motion at `150ms` to `200ms` with automatic opacity degradation under reduced-motion preferences.
- Keyboard-first workflows anchored by the global `⌘K` command palette, focus-trapped dialogs, and contextual batch action bars.

## Colors

The palette balances cool architectural slate in light mode and obsidian zinc in dark mode against one authoritative cobalt action signal and four restrained semantic telemetry tones.

### Primary
- **Cobalt Signal**, `#326ce5`: Primary action fills, active tab indicators, selected navigation icons, and keyboard focus rings.
- **Cobalt Deep**, `#2556c4`: Primary button hover and pressed state fill.
- **Sky Telemetry**, `#63b9f2`: Secondary brand highlight and dark-surface active accents.

### Neutral
- **Canvas Slate**, `#f1f5f9`: Outer light-mode application shell and sidebar ground mapped to `--surface-canvas`.
- **Panel White**, `#ffffff`: Elevated light-mode cards, page headers, inputs, and table containers mapped to `--surface-panel`.
- **Surface Mist**, `#f8fafc`: Subtle light-mode table headers, nested subcards, and secondary footer bands mapped to `--surface-subtle`.
- **Hairline Slate**, `#e2e8f0`: Default light-mode structural divider and card border mapped to `--border-subtle`.
- **Rule Strong**, `#cbd5e1`: Light-mode form control borders and hover divider emphasis mapped to `--border-strong`.
- **Ink Obsidian**, `#0f172a`: Primary headings, table keys, and metric numerals in light mode mapped to `--text-primary`.
- **Ink Slate**, `#475569`: Secondary copy, form labels, and inactive navigation items in light mode mapped to `--text-secondary`.
- **Ink Muted**, `#64748b`: Helper text, timestamps, and placeholders maintaining at least 4.5:1 contrast on white mapped to `--text-muted`.
- **Obsidian Canvas**, `#09090b`: Dark-mode outer shell and sidebar ground.
- **Obsidian Panel**, `#18181b`: Dark-mode cards, tables, modals, and command palette container.
- **Obsidian Border**, `#27272a`: Dark-mode 1px structural borders and table row dividers.

### Semantic Signals
- **Signal Emerald**, `#059669`: Online bridges, ready sandboxes, passing model checks, and succeeded webhook deliveries.
- **Signal Amber**, `#d97706`: Pending human approvals, waking instances, cost readouts, and warning banners.
- **Signal Crimson**, `#dc2626`: Destructive actions, failed runs, revoked keys, and sync error banners.
- **Signal Violet**, `#7c3aed`: Long-term memories, memory consolidation jobs, and OMP runtime badges.

### Named Rules
**The Single-Accent Signal Rule.** Reserve Cobalt Signal `#326ce5` strictly for interactive primary actions, active navigation state, and keyboard focus rings. Never use brand cobalt as decorative card fills or passive metric backgrounds.

**The Crisp Hairline Rule.** Separate every panel, header, and table row with 1px structural borders using `#e2e8f0` in light mode and `#27272a` in dark mode. Avoid mixing warm gray, neutral, and cool slate surfaces within the same viewport.

## Typography

**UI Sans & Mono Data Pairing:** Proportional system UI sans-serif with `PingFang SC`, `Hiragino Sans GB`, and `Microsoft YaHei` carries navigation, headings, buttons, and copy, while self-hosted `JetBrains Mono` via `@fontsource/jetbrains-mono` renders technical identifiers, model slugs, timestamps, code blocks, and keyboard shortcuts. Global `font-variant-numeric: tabular-nums` keeps run counts, durations, token totals, and costs vertically aligned across every table and readout.

### Hierarchy
- **Display**: `700` weight, `2.25rem`, `1.15` line-height, `-0.025em` tracking. Reserved for the authentication brand mark lockup.
- **Headline**: `700` weight, `1.5rem`, `1.25` line-height, `-0.02em` tracking. Used for standalone auth headings and major documentation banners.
- **Title**: `600` weight, `1rem`, `1.35` line-height, `-0.015em` tracking. Used uniformly inside every console `PageHeader` heading.
- **Body**: `400` weight, `0.75rem`, `1.5` line-height. Standard console text for tables, descriptions, inputs, and buttons.
- **Label**: `500` weight, `0.6875rem`, `1.35` line-height, `0.01em` tracking. Used for badges, keyboard hints, and chart axis ticks.

## Layout

The console shell pairs a fixed `252px` full-height `#f7f8fa` left navigation rail with a pure white `#ffffff` workspace and flush `56px` white `PageHeader`. The sidebar brand lockup flows directly into the white `⌘K` trigger and navigation groups without a horizontal header cut, while a single `1px` vertical hairline separates the rail from the main canvas. All 14 admin navigation items fit within a single viewport down to `660px` height with zero scrolling.

- Horizontal page padding is `28px` across headers and content bodies.
- Operational console pages expand to full fluid width flush with `PageHeader` edges, while multi-column card grids scale up to 4 columns at `2xl` viewports and narrow forms such as password updates keep `max-w-md`.
- Stat cards render in 3-column or 4-column responsive grids with `14px` to `16px` gaps.
- Toolbar rows align search inputs, filter tabs, and contextual batch bars on a single flex-wrap baseline above data tables.
- Spacing follows the five-step rhythm: `4px` micro gaps, `8px` control clusters, `14px` card padding and header vertical rhythm, `20px` section spacing, and `28px` viewport margins.

## Elevation & Depth

Static surfaces use flat tonal layering paired with crisp 1px borders. Drop shadows appear exclusively on transient floating layers that obscure underlying workspace content.

**The Single Elevation Rule.** Never combine a soft drop shadow with a static bordered card or button. Static containers declare depth once via `1px` border plus surface contrast; only floating overlays declare box shadows.

### Shadow Vocabulary
- **Overlay Popover**: `0 10px 25px -5px rgba(15, 23, 42, 0.14), 0 4px 10px -4px rgba(15, 23, 42, 0.08)`. Used on `Select` menus, `ActionMenu` dropdowns, and the tenant switcher popover.
- **Overlay Dialog**: `0 24px 48px -12px rgba(15, 23, 42, 0.28)`. Used on `Modal`, `ConfirmDialog`, `Drawer`, and `CommandPalette` panels above a dimmed `rgba(2, 6, 23, 0.45)` backdrop.

## Shapes

Corner geometry follows a strict three-tier ladder anchored on `--radius-control`, `--radius-surface`, and `--radius-overlay`:

- **Controls and Badges**, `6px`: Buttons, text inputs, selects, checkboxes, search triggers, navigation items, and status badges.
- **Surfaces and Workspace Shell**, `8px`: Main `<main>` inset frame, `CLS.card` containers, `StatCard`, `DataTable` frames, `EmptyState` panels, and dropdown popovers.
- **Floating Overlays**, `12px`: `Modal`, `ConfirmDialog`, and `CommandPalette` dialogs.
- **Status Indicators**, `9999px`: Live pulse status dots, approval count pills, and progress bar tracks.
- **Empty State Texture**: `.apex-dot-surface` echoes the login dot matrix at subtle `20px` spacing inside dashed `EmptyState` containers without adding visual noise to active tables.

## Components

### Buttons
Crisp engineering controls built with `6px` corners, `150ms` transitions, `active:scale-[0.985]` press feedback, and 2px cobalt focus rings.
- **Primary**: `Cobalt Signal` `#326ce5` fill, white text, `32px` standard height or `24px` in `xs` table rows, darkens to `#2556c4` on hover.
- **Secondary**: `Panel White` fill, `1px solid #cbd5e1` border, `Ink Obsidian` text, shifts to `#f8fafc` on hover.
- **Semantic Soft & Danger**: Tinted 50-level backgrounds with 200-level borders for `soft`, `emeraldSoft`, `amberSoft`, and `danger` row actions; disabled buttons drop to `50%` opacity.

### Inputs and Selects
Single-line `32px` controls with `6px` corners, `1px solid #cbd5e1` borders, and `Ink Muted` `#64748b` placeholders. Focus transitions to a `#326ce5` border and `2px` cobalt halo. Portaled `Select` menus open with `.apex-popover-in` animation, keyboard arrow navigation, and Escape focus restoration.

### PageHeader
Unified top bar shared across every console view with `28px` horizontal padding, `14px` vertical padding, optional back button, `18px` semibold title, status/count badges, right-aligned primary actions, and integrated underline `<Tabs>` attached directly to the bottom hairline border.

### Cards and StatCards
Flat `8px` surfaces with `1px solid #e2e8f0` borders and `14px` to `16px` padding. `StatCard` pairs an `11px` muted label with an `18px` bold tabular-nums readout and single-line sub-metric.

### DataTable and Batch Action Bar
Sortable `8px` bordered tables with `Surface Mist` headers, `11.5px` uppercase column labels, shimmer skeleton loading rows, and rich `EmptyState` fallbacks via `emptyNode`. Selecting one or more rows reveals an inline cobalt-tinted contextual batch bar right above the table using `.apex-popover-in` motion.

### CommandPalette
Keyboard-first `⌘K` / `Ctrl+K` launcher built inside a `12px` focus-trapped dialog with `.apex-modal-in` motion. Searches quick actions, all navigation views, live Agent instances, and tenant workspaces with arrow-key navigation and instant execution.

### Observability Trend Chart
Single-metric bar chart with a `Runs` / `Avg Duration` / `Cost` tab switcher, formatted Y-axis scale ticks aligned to horizontal dashed reference lines, keyboard-focusable bar columns, failure top caps on run volume bars, and a live tabular-nums detail readout strip below the plot.

### EmptyState and Skeletons
Dot-matrix `.apex-dot-surface` panels pairing an inline icon and `h2` heading, concise description, and direct primary CTA when no filter is active. Standalone empty states use an `8px` dashed border, while table-embedded empty states render borderless inside the table card. Async fetches render matching structural skeletons via `CardSkeletonGrid`, table row skeletons, and resource card skeletons instead of blank spinners.

## Do's and Don'ts

### Do:
- **Do** use `PageHeader` for every top-level console page and keep primary actions right-aligned inside its `actions` slot.
- **Do** adhere to the three-tier corner ladder: `6px` for controls and badges, `8px` for cards and workspace frames, and `12px` for modal dialogs.
- **Do** keep `JetBrains Mono` and `tabular-nums` uniform across tables, metrics, badges, and developer docs.
- **Do** render structural skeletons while loading initial page data and provide a direct primary CTA inside unfiltered `EmptyState` views.
- **Do** honor `prefers-reduced-motion: reduce` by degrading slide/scale entrances to a `100ms` opacity fade.
- **Do** use a single unit per chart view with explicit Y-axis ticks and keyboard-focusable data points.

### Don't:
- **Don't** add `shadow-xs` or drop shadows to static `CLS.card` containers or standard buttons.
- **Don't** mix `neutral-*` surfaces with `slate-*` light surfaces or `zinc-*` dark surfaces.
- **Don't** plot metrics with incompatible units on the same vertical axis in a single bar group.
- **Don't** use `text-slate-400` for body labels, timestamps, or placeholders on light backgrounds where contrast drops below 4.5:1.
- **Don't** attach parenthetical background explanations or asides in interface copy, empty states, or documentation.
- **Don't** replace empty-table workflows with bare text when users can create the resource directly from the empty state.
