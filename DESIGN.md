---
name: Blue-Green Lab
description: A live blue-green deploy drawn as a metro line map, with broadcast roles for which line is on air.
colors:
  midnight: "#13204a"
  midnight-2: "#1d2d63"
  porcelain: "#f7f5ef"
  enamel: "#ffffff"
  ink: "#13204a"
  ink-2: "#4a5575"
  rule: "rgb(19 32 74 / 0.16)"
  rule-strong: "rgb(19 32 74 / 0.32)"
  blue: "#1f4fd1"
  blue-tint: "#e7edfb"
  green: "#16834a"
  green-ink: "#0f6a3a"
  green-tint: "#e3f2e9"
  scarlet: "#c62f26"
  scarlet-tint: "#fbe9e7"
  amber: "#f2a900"
  amber-ink: "#7a4f00"
  amber-tint: "#fdf3d6"
  fill: "#eceef3"
  fill-hover: "#f0f1f5"
  gutter: "#efede6"
  ink-3: "#6a7290"
  rail-ok: "#7fdaa5"
  rail-bad: "#ff9a90"
typography:
  figure:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "32px"
    fontWeight: 700
    lineHeight: 1.15
  title:
    fontFamily: "Hanken Grotesk, system-ui, -apple-system, Segoe UI, sans-serif"
    fontSize: "22px"
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "-0.01em"
  headline:
    fontFamily: "Hanken Grotesk, system-ui, -apple-system, Segoe UI, sans-serif"
    fontSize: "18px"
    fontWeight: 700
    letterSpacing: "-0.005em"
  body:
    fontFamily: "Hanken Grotesk, system-ui, -apple-system, Segoe UI, sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.5
  label:
    fontFamily: "Hanken Grotesk, system-ui, -apple-system, Segoe UI, sans-serif"
    fontSize: "14px"
    fontWeight: 700
    letterSpacing: "0.08em"
  mono:
    fontFamily: "JetBrains Mono, ui-monospace, monospace"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.55
rounded:
  tally: "3px"
  sm: "8px"
  md: "10px"
  pill: "999px"
spacing:
  xs: "6px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "20px"
components:
  button-primary:
    backgroundColor: "{colors.midnight}"
    textColor: "{colors.porcelain}"
    rounded: "{rounded.sm}"
    padding: "8px 14px"
    height: "44px"
  button-primary-hover:
    backgroundColor: "{colors.midnight-2}"
  button-secondary:
    backgroundColor: "{colors.enamel}"
    textColor: "{colors.blue}"
    rounded: "{rounded.sm}"
    padding: "8px 14px"
  button-secondary-hover:
    backgroundColor: "{colors.blue-tint}"
  button-danger:
    backgroundColor: "{colors.enamel}"
    textColor: "{colors.scarlet}"
    rounded: "{rounded.sm}"
    padding: "8px 14px"
  button-danger-hover:
    backgroundColor: "{colors.scarlet-tint}"
  button-ghost:
    textColor: "{colors.ink-2}"
    rounded: "{rounded.sm}"
    padding: "8px 14px"
  chip:
    backgroundColor: "{colors.enamel}"
    textColor: "{colors.ink}"
    rounded: "{rounded.pill}"
    padding: "5px 14px"
    height: "44px"
  chip-hover:
    backgroundColor: "{colors.midnight}"
    textColor: "{colors.porcelain}"
  panel:
    backgroundColor: "{colors.enamel}"
    rounded: "{rounded.md}"
    padding: "16px"
  on-air-tally:
    backgroundColor: "{colors.amber}"
    textColor: "{colors.midnight}"
    typography: "{typography.label}"
    rounded: "{rounded.tally}"
    padding: "0 8px"
  line-badge-active-blue:
    backgroundColor: "{colors.blue}"
    textColor: "{colors.enamel}"
    rounded: "{rounded.pill}"
    height: "40px"
  line-badge-active-green:
    backgroundColor: "{colors.green}"
    textColor: "{colors.enamel}"
    rounded: "{rounded.pill}"
    height: "40px"
  well:
    backgroundColor: "{colors.porcelain}"
    textColor: "{colors.ink}"
    typography: "{typography.mono}"
    rounded: "{rounded.sm}"
---

# Design System: Blue-Green Lab

## Overview

**Creative North Star: "The Midnight Transit Diagram"**

Traffic is a metro service. nginx is the interchange, Blue and Green are two lines, and the line on PROGRAM carries every request. Zero downtime reads as a service line with no gap. The world is enamel signage: a midnight rail across the top, a porcelain ground, white enamel panels with a navy hairline, round line badges, interchange rings and stops on a continuous line. Broadcast Gallery lends only its role words: PREVIEW, PROGRAM, ON AIR, TAKE.

Density is an operator's desk: one working screen that is watched more than clicked. Depth is flat. Colour carries meaning, not decoration. The system refuses the grey card dashboard with status pills.

**Key Characteristics:**
- Midnight rail, porcelain ground, white enamel panels with a hairline rule.
- Two line colours (Blue, Green) that always mean the two environments.
- Amber is the single accent: on air, the monitor clock, what just happened.
- Station-label caps with open tracking for labels; mono for figures, JSON and logs.
- Flat surfaces; state is shown by fill, band and line, not by shadow.

## Colors

Signage colours on porcelain: one dark, two line colours, one accent, one failure colour.

### Primary
- **Midnight Enamel** (`--midnight`): the top rail, the primary button, the interchange ring, chip hover fill. Also the ink colour (`--ink`). `--midnight-2` is the primary button hover.

### Secondary
- **Cobalt Line** (`--blue`, tint `--blue-tint`): the Blue environment everywhere (line, badge, stop, service-line dot, live instance band), plus the focus ring and the secondary button.
- **Green Line** (`--green`, text `--green-ink`, tint `--green-tint`): the Green environment, success status, completed stage.

### Tertiary
- **Signal Amber** (`--amber`, text `--amber-ink`, tint `--amber-tint`): ON AIR tallies, the TAKE flag, the traffic dot, the monitor numeral, the stage bar fill, the newest stop ring, the confirm row, unsaved state, `::selection`.
- **Fault Scarlet** (`--scarlet`, tint `--scarlet-tint`): failure only. Failed responses, error badges and logs, the Restart button, the failed stage.

### Neutral
- **Porcelain** (`--porcelain`): page ground, and the inset wells (editor, logs, response, route band). A sanctioned exception to the cream-palette detector rule, recorded in `.impeccable/config.json`.
- **Enamel White** (`--enamel`): panels, buttons, chips, unfilled stops.
- **Slate Ink** (`--ink-2`): secondary text, labels, metadata.
- **Fills** (`--fill`, `--fill-hover`, `--gutter`): neutral badge fill and ghost hover, button hover, editor gutter. **Faint Ink** (`--ink-3`): line numbers and log times.
- **Rail status text** (`--rail-ok`, `--rail-bad`): the stage label on the midnight rail at completed and failed (light enough for the dark ground).
- **Hairline** (`--rule`) and **Strong Hairline** (`--rule-strong`): panel borders, row dividers, control borders, the unlit service line.

### Named Rules
**The Two Lines Rule.** Blue and Green mean the two environments and nothing else, except Blue as the focus ring and secondary action.

**The One Accent Rule.** Amber marks what is on air or what just happened. If nothing is live or changing, no amber shows.

**The Scarlet Means Failure Rule.** Scarlet appears only for a failed request, an error, a failed stage, or a destructive action.

## Typography

**Body Font:** Hanken Grotesk (with system-ui, -apple-system, Segoe UI, sans-serif)
**Label/Mono Font:** JetBrains Mono (with ui-monospace, monospace)

**Character:** A plain grotesk for signage and headings, a mono for anything a machine wrote (JSON, logs, ids, timings, figures). Both are self-hosted variable woff2 files in `viz/vendor/fonts/`.

### Hierarchy
- **Figure** (mono 700, 32px, 1.15): HTTP, Latency and the Monitor countdown.
- **Title** (700, 22px, 1.2; 19px under 600px): the page title on the rail.
- **Headline** (700, 18px): panel headings.
- **Body** (400, 15px, 1.5): default text, buttons (600), switch label.
- **Label** (700, 14px, 0.08em, uppercase): station labels, role names, instance badges, TAKE and ON AIR.
- **Mono** (400, 14px, 1.55): editor, logs, response JSON, instance stats with tabular figures.

### Named Rules
**The Fourteen Floor Rule.** No text is smaller than 14px.

**The Station Clock Rule.** Key numbers (HTTP, Latency, Monitor) are mono at 28px or larger; the build uses 32px.

**The Machine Wrote It Rule.** Ids, versions, timestamps, JSON and logs are set in JetBrains Mono.

## Layout

Three columns on desktop (`minmax(300px, 1fr) minmax(340px, 1.1fr) minmax(300px, 0.9fr)`): Next release on the left, Containers over Event log in the middle, Test client on the right. Max width 1560px, page padding 16px 20px, column gap 16px. Event log stretch to fill the remaining height so no empty band sits at the bottom.

The rail is sticky, midnight, min-height 76px, with title, stage bar and monitor clock in one row.

- 601–1100px: two columns, `"release client" "instances logs"`, logs fixed at 320px.
- Under 860px: the rail stacks the stage bar under the title; the subtitle hides.
- Under 600px: one column in the order Test client, Next release, Containers, Event log. Gap 12px, panel padding 14px, controls at least 44px tall.

Spacing rhythm steps through 6, 8, 12, 16 and 20px.

## Elevation & Depth

Flat. No surface casts a shadow. Depth comes from tone: porcelain ground, white enamel panels, porcelain wells inset into panels, a tinted band under the live instance. The only `box-shadow` values are rings: the midnight ring around the traffic dot (`0 0 0 2px`), the amber ring on the newest stop (`0 0 0 2px`), and the interchange pulse.

### Named Rules
**The Flat Enamel Rule.** Panels stay flat with a 1px hairline. State shows through fill, band and line colour, never through lift.

## Shapes

Round line badges and stops, softly rounded panels (`{rounded.md}`) and controls (`{rounded.sm}`), pill chips and badges (`{rounded.pill}`), near-square tallies (`{rounded.tally}`, 3–4px). Lines are 4–6px strokes with rounded ends. A failed response turns its round stop into a scarlet diamond (rotated square), so failure does not depend on colour alone.

## Components

### Buttons
- **Shape:** gently rounded (8px), min-height 44px, 600 weight.
- **Primary:** midnight fill, porcelain text, 700 weight. Deploy is full-width at 48px (`act-wide`).
- **Secondary:** enamel with cobalt text and a cobalt border at 45%; hover fills `--blue-tint`.
- **Danger:** enamel with scarlet text; hover fills `--scarlet-tint`.
- **Ghost:** transparent, slate ink; hover a light grey fill.
- **Focus:** 3px solid `--blue` outline, 2px offset. **Disabled:** 0.42 opacity.

### Chips
- **Style:** enamel pill, strong hairline border, 14px 600, min-height 44px.
- **Hover:** fills midnight with porcelain text, like a lit station sign.

### Cards / Containers
- **Panel:** enamel, 1px `--rule` border, 10px radius, 16px padding. Head row with an 18px heading and a hairline under it.
- **Wells:** porcelain inset with a hairline and 8px radius for the editor, logs and response JSON.

### Inputs / Fields
- **Select:** custom chevron (inline SVG data URI), strong hairline, 8px radius, 14px 600.
- **Auto switch:** 42×24 track; on, the track goes midnight and the knob amber. The real checkbox sits over the track so it stays focusable.
- **Confirm row:** inline amber-bordered row on `--amber-tint`, never a modal.

### Navigation
The midnight rail is the only chrome: title, stage bar (amber fill; green on completed, scarlet on failed) and the monitor clock (amber mono numeral in an amber-bordered box).

### Instance Rows (signature)
Rows on a line, not cards. A hairline between rows; each id is mono with a round stop in its line colour. The row carrying traffic sits on a band of its line tint with a filled stop and an amber ON AIR tally. Badges are uppercase text tallies separated by a middle dot, not pills. Stats are mono with tabular figures.

### Route Map (signature)
Blue badge, line, nginx interchange ring, line, Green badge, with PROGRAM and PREVIEW role labels over the ends. The PROGRAM line is filled; the other line drops to 0.22 opacity and its badge is outlined. The amber traffic dot sits at the PROGRAM end and slides through the interchange on a switch (450ms). During `switching` the ring pulses amber. Once the state shows traffic on the other line, a TAKE flag replaces the nginx label for 1.2 s; it never shows before the real switch.

### Service Line (signature)
The last 30 responses as 30 stops on one unbroken line that snakes: row 1 left to right, a bend on the right, row 2 right to left, oldest first. Stops take the colour of the line that served them; failures are scarlet diamonds; the newest stop has an amber ring.

## Do's and Don'ts

### Do:
- **Do** keep the page labels stable, including "Blue-green lab", "Not live", the four preset names, "Reset", "Rollback", "Restart", "Deploy", "Every instance", "Send one request" and "Every 2.5 s".
- **Do** keep the phone order Test client, Next release, Containers, Event log.
- **Do** keep text at 14px or larger and key numbers (HTTP, Latency, Monitor) at 28px or larger.
- **Do** animate state changes for 300–600ms with `--ease` (`--t` is 450ms). `--t-fast` (150ms) is for hover and press feedback only.
- **Do** remove all animation and transition under `prefers-reduced-motion: reduce`.
- **Do** self-host every font and asset; load nothing from another origin.
- **Do** preserve the test hooks: `data-testid` attributes, element ids, `.hit`, `.going`, `.ask` and the label text.

### Don't:
- **Don't** loop any animation at rest. The interchange pulse runs only while the stage is `switching`.
- **Don't** use Blue or Green for anything but the two environments (Blue as focus ring and secondary action excepted).
- **Don't** use amber when nothing is live or changing, or scarlet for anything but failure.
- **Don't** add shadows to lift panels or rows.
- **Don't** wrap instances in nested cards or status pills; they are rows on a line.
