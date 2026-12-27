---
name: Apex Agent Hub
description: Avant-garde precision engineering console for autonomous AI agent runtimes, multi-agent swarms, model gateways, and execution telemetry
colors:
  obsidian-cta: "#111318"
  obsidian-hover: "#252836"
  precision-indigo: "#4F46E5"
  precision-indigo-dark: "#6366F1"
  precision-indigo-ink: "#3730A3"
  shell-alabaster: "#F2F3F7"
  canvas-mist: "#F7F8FB"
  panel-white: "#FFFFFF"
  subtle-surface: "#F9FAFC"
  border-subtle: "#E5E7EE"
  border-strong: "#D0D4E0"
  ink-primary: "#111318"
  ink-secondary: "#484E5C"
  ink-muted: "#606675"
  dark-shell: "#090B10"
  dark-canvas: "#0D1017"
  dark-panel: "#12151E"
  dark-elevated: "#171B26"
  dark-border: "#222634"
  signal-emerald: "#059669"
  signal-amber: "#D97706"
  signal-crimson: "#DC2626"
  signal-violet: "#7C3AED"
typography:
  display:
    fontFamily: "Onest, -apple-system, BlinkMacSystemFont, PingFang SC, HarmonyOS Sans SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "2.25rem"
    fontWeight: 600
    lineHeight: 1.12
    letterSpacing: "-0.035em"
  page-title:
    fontFamily: "Onest, -apple-system, BlinkMacSystemFont, PingFang SC, HarmonyOS Sans SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "1.125rem"
    fontWeight: 600
    lineHeight: 1.3
    letterSpacing: "-0.022em"
  section:
    fontFamily: "Onest, -apple-system, BlinkMacSystemFont, PingFang SC, HarmonyOS Sans SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "0.875rem"
    fontWeight: 600
    lineHeight: 1.35
    letterSpacing: "-0.015em"
  body:
    fontFamily: "Onest, -apple-system, BlinkMacSystemFont, PingFang SC, HarmonyOS Sans SC, Hiragino Sans GB, Microsoft YaHei, Noto Sans CJK SC, sans-serif"
    fontSize: "0.84375rem"
    fontWeight: 400
    lineHeight: 1.5
    letterSpacing: "0"
  label:
    fontFamily: "JetBrains Mono, ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace"
    fontSize: "0.71875rem"
    fontWeight: 500
    lineHeight: 1.35
    letterSpacing: "0.01em"
rounded:
  badge: "5px"
  control: "7px"
  surface: "10px"
  overlay: "12px"
  shell: "12px"
  pill: "9999px"
spacing:
  xs: "4px"
  sm: "8px"
  md: "16px"
  lg: "24px"
  xl: "32px"
components:
  button-primary:
    backgroundColor: "{colors.obsidian-cta}"
    textColor: "{colors.panel-white}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "32px"
  button-secondary:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "32px"
  input-field:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "34px"
  page-header:
    backgroundColor: "{colors.panel-white}"
    textColor: "{colors.ink-primary}"
    typography: "{typography.page-title}"
    padding: "14px 28px"
  status-badge:
    backgroundColor: "{colors.subtle-surface}"
    textColor: "{colors.ink-secondary}"
    typography: "{typography.label}"
    rounded: "{rounded.badge}"
    padding: "2px 7px"
---

# Design System: Apex Agent Hub

## Overview

**Creative North Star: "Kinetic Obsidian & Precision Indigo"**

Apex Agent Hub is an avant-garde engineering operations console for deploying autonomous cloud agents, coordinating multi-agent swarms, managing model gateways, and inspecting live execution trajectories. It pairs a disciplined three-layer neutral tonal hierarchy with a single electric **Precision Indigo (`#4F46E5` / `#6366F1`)** accent and self-hosted **Onest + JetBrains Mono** typography.

**Key Characteristics:**
- **Inset Architectural Shell**: A full-height L0 rail (`#F2F3F7` light / `#090B10` dark) frames a crisp L1 inset rounded workspace (`#FFFFFF` light / `#12151E` dark, `rounded-xl`, `1px` structural hairline), giving the console native desktop precision.
- **Self-Hosted Onest + JetBrains Mono**: Variable `Onest` carries navigation, sculpted `18px` page titles, `14px` section headings, and `13.5px` UI copy with clean CJK fallback; `JetBrains Mono` with `tabular-nums` renders technical IDs, model slugs, latency, tokens, costs, and code.
- **Single Precision Accent**: Obsidian Ink (`#111318` light / `#F3F4F8` dark) anchors primary actions, while Precision Indigo (`#4F46E5` light / `#6366F1` dark) illuminates active tabs, active navigation indicators, focus rings, selected controls, links, and primary telemetry series.
- **WCAG AA Contrast Floor**: All readable copy, table headers, helper text, and input placeholders meet ≥ 4.5:1 contrast (`#606675` minimum in light mode, `#939BAC` minimum in dark mode).
- **Honest Semantic Badges**: Five distinct, low-saturation tinted badge tones (`slate`, `indigo`/`blue`, `emerald`, `amber`, `red`, plus `violet` for streaming/AI protocol tags) with crisp 1px borders.

## Named Rules

- **The One-Primary-CTA Rule.** Render at most one solid Obsidian primary CTA per viewport; hide duplicate header create actions when a zero-item `EmptyState` owns the screen.
- **The Two-Bar Chrome Budget.** Interactive workspaces (Session Detail, Swarm Chat) keep at most two horizontal chrome bars above the primary canvas.
- **The Three-Layer Tonal Surface Rule.** Establish hierarchy through surface step contrast (L0 shell → L1 workspace/cards → L2 overlays) and crisp `1px` borders; reserve drop shadows exclusively for floating layers (`Modal`, `Drawer`, `Popover`, `Select`, `CommandPalette`, `Toast`).
- **The Accessible Interactive Rule.** Every custom form control binds `id`/`aria-describedby` via `Field`, `Tabs` and `ActionMenu` support keyboard arrow navigation, modals trap and return focus via `useDialogA11y`, and destructive bulk/team/gateway deletions require explicit confirmation.

## Do's and Don'ts

### Do:
- **Do** use `Onest` for proportional UI and `JetBrains Mono` + `tabular-nums` for IDs, counts, latencies, tokens, costs, and code.
- **Do** frame studio and configuration sections as elevated L1 white cards over the L0.5 `#F7F8FB` / `#0D1017` canvas.
- **Do** keep readable muted copy at `text-zinc-500` (`#606675`) or darker in light mode and `dark:text-zinc-400` in dark mode.
- **Do** honor `prefers-reduced-motion: reduce` and preserve crisp indigo keyboard focus rings.

### Don't:
- **Don't** mix legacy `slate-*` classes into the `zinc`/CSS-variable surface system.
- **Don't** collapse distinct semantic badge tones into identical neutral gray rectangles.
- **Don't** add drop shadows to static cards or inline controls.
- **Don't** use `<11px` font sizes or `text-zinc-400` on readable text, table headers, or placeholders.
