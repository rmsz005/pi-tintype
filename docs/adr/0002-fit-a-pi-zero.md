# 0002. Every feature fits a Pi Zero W's budget

* Status: Accepted
* Date: 2026-10-01

## Context

The reference device is a Pi Zero W: one 1 GHz ARMv6 core, 512 MB RAM (less
camera memory), 2.4 GHz Wi-Fi that can be weak. An early dashboard polled
eagerly; when the Pi slowed down, requests piled up and it fell over. As the
owner put it: "this is not EC2 with 64 GB of RAM, every bit should be
optimized for the device".

## Decision

Every feature is designed for the Pi Zero W's budget first:

* The camera runs only while something needs it (live view, a photo, focus
  assist).
* Clients poll with one request in flight at most, back off on errors and stop
  while hidden; the server caches its state response and gzips/ETags what it
  serves.
* Heavy work happens in the browser when it can (timelapse player, video
  export, graphs), not on the Pi.
* Background jobs are throttled (e.g. measuring older photos sleeps between
  files).
* New dependencies and daemons need a reason; idle CPU stays at ~0%.

## Consequences

* The same software runs comfortably on bigger Pis.
* Some features are deliberately modest (live view ~8 fps at full-resolution
  mode on a Zero; thumbnail-based player).
* Performance claims are measured on the Zero and stated with numbers.
