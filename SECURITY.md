# Security

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use GitHub's
private vulnerability reporting: on the repository page choose
**Security > Report a vulnerability** (a private security advisory). Say what
you found, how to reproduce it and which version (`tintype -version`) you ran.

You get an answer within a week. A fix is released as a normal patch release
and credited in the advisory, unless you prefer not to be named.

Only the latest release is supported. Problems in ocellus (the camera server)
go to the ocellus repository in the same way.

## Trust model

tintype is built for a **home or lab network you trust**. It is not meant to
be put on the public internet.

* **LAN only.** The dashboard, the API and the live video have no login by
  default. Anyone who can reach the Pi's ports can see the camera and change
  settings or delete photos, for example with `curl`. Keep the Pi off guest
  Wi-Fi and do not forward its ports. If the Pi has a public IPv6 address,
  install the optional IPv6 firewall (`make install-ipv6-firewall`, see the
  README).
* **Web pages are blocked, devices are not.** On by default: a check that
  refuses cross-site requests that change something, and a content-type
  check. A Host
  check against DNS rebinding logs unknown host names and, once you set
  `TINTYPE_HOST_CHECK=enforce`, refuses them. These stop a web page open in
  a browser on your network, not another device.
* **Optional login token.** Set `TINTYPE_TOKEN_FILE` to a file holding a
  secret (at least 16 characters, mode 600, owned by `tintype`) and every
  change needs it; add `TINTYPE_TOKEN_READS=1` and photos, live video and
  other reads need it too. Wrong guesses are rate limited. Use HTTPS with
  it: over plain HTTP the token can be read on the network. `/metrics` and the
  dashboard's stylesheet stay open.
* **Unix socket.** ocellus listens only on `/run/ocellus/ocellus.sock`, in a
  directory with mode 0750 and group `ocellus`. Only root, ocellus and members
  of group `ocellus` (tintype) can talk to it. The socket has no other
  authentication, so do not add other users to that group. `STILL` can write
  only inside one directory (`OCELLUS_STILL_DIR`, default `/var/lib/tintype`).
* **Separate users and a sandbox.** ocellus runs as user `ocellus` (group
  `video` for the camera) and tintype as user `tintype`, each in a systemd
  sandbox: read-only system, private `/tmp`, no new privileges, restricted
  capabilities, network families and system calls. ocellus has no network at
  all. tintype may bind its ports and reboot the Pi; restarts and clean
  reboots go through request files that small root path units act on.
  tintype cannot change ocellus's environment (`/etc/ocellus/env` is
  root's): it writes only the colour profile's name to
  `/var/lib/tintype/ocellus/tuning`, and ocellus uses it only if it names a
  file libcamera ships. Details and the exact permissions:
  [docs/runbooks/sandbox-units.md](docs/runbooks/sandbox-units.md).

## What a default install exposes

| Port | Program | What |
|---|---|---|
| 8080/tcp | tintype | the dashboard, the JSON API, photos, live video (MP4) and `/metrics` over HTTP |
| 443/tcp | tintype | the same over HTTPS, with a certificate from a local certificate authority that tintype makes (browsers warn until you trust it); or your own certificate (`TINTYPE_TLS_CERT`, `TINTYPE_TLS_KEY`) |
| 8554/tcp | tintype | RTSP live video (`rtsp://<pi>:8554/cam`) |
| none | ocellus | only the Unix socket `/run/ocellus/ocellus.sock`; no network port |

The optional extras open more: Pi health metrics on `:9100` (node_exporter,
`make install-monitoring`). SSH on the Pi is yours to secure (keys, no
password login). Photo copies to S3-compatible storage and the before-photo
hook are off until you configure them; their secrets belong in files under
`/etc/tintype` that only root can read.
