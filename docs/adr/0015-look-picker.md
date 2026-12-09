# 0015. The look picker: one viewer, a shared zone, a compare divider

* Status: Accepted
* Date: 2026-10-02
* Amends: [0014](0014-presets-with-preview-photos.md)

## Context

The first presets sheet was a grid of nine photos: fine for an overview,
poor for telling close looks apart. The owner wanted to swipe between looks,
compare two side by side, and look at the whole frame, the focus spot at
100% or any area, on a phone as well as on a desktop. A clickable mockup was
agreed first.

## Decision

* One big **viewer** with a **filmstrip** of looks below and a "Use this
  look" bar. Change look by swiping (when the whole frame shows), the ‹ ›
  arrows, the filmstrip, or ← →.
* A **zone** shared by every look: Whole, Focus spot (the focus box at 100%,
  one sensor pixel per screen pixel), Custom (draw a box, pinch, scroll or
  drag). Changing look keeps the zone, so the same pixels are compared.
* **Compare**: look A and look B over the same zone, split by a draggable
  divider. Tap A or B, then a look, to change that side. Chosen over two
  side-by-side panes: it shows the same pixels touching, and works on a phone.
* **Grid**: all looks at once, to narrow down; also the start before any
  photo is taken.
* Thumbnails show at once; the full photos replace them as they load.
* Keys on a desktop: ← → look, W whole, S focus spot, C compare, G grid, Esc.

## Consequences

Close looks can be told apart (sharpening and colour differences are easy to
see across the divider). The picker is a full-screen view of its own, with
its own gestures; the dashboard's shortcuts stand down while it is open.
