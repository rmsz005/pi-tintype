# 0004. The dashboard: plain ES modules, an event bus, no build step, phone first

* Status: Accepted
* Date: 2026-10-02

## Context

The dashboard started as one 1,700-line HTML file. It is used mostly from a
phone. A build toolchain (npm, bundler) would add dependencies and a build
step for a page that has no third-party code.

## Decision

* Markup in `index.html`, styles in `app.css`, one ES module per part of the
  page (settings, status, live, focus, timelapse, gallery, lightbox, player,
  dashboards) plus shared basics (dom, format, api, bus).
* Modules don't reach into each other: they announce changes on a small event
  bus (`settings`, `status`, `photos`, `live`, `focus`, `stopped`).
* No build step; `modulepreload` fetches all modules at once; the server
  gzips and ETags each file.
* Phone first: 44 px touch targets, safe-area insets, and touch input that
  can't change settings by accident (sliders only move on a deliberate
  sideways drag).

## Consequences

* Nothing to install to work on the UI; what's in the repository is what runs.
* No framework, so complex UI state is hand-managed; keep pages simple.
* Touch behaviour is covered by emulated-touch tests (`make ui-test`).
