# 0018. HTTPS with tintype's own certificate authority

* Status: Accepted
* Date: 2026-10-03

## Context

The owner wanted a Copy button in the photo viewer. Browsers only allow
pages to put an image on the clipboard in a secure context: HTTPS, or
localhost. The dashboard was plain HTTP on the local network
(`http://<pi-address>:8080`), so copying was impossible, and so are other
features browsers keep for secure pages (installing as an app, keeping the
screen on). Options: a browser flag on each device (desktop and Android
Chrome only, not iPhone); a self-signed certificate (a warning on every
visit, and browsers still treat the page as not trusted); or a certificate
from an authority the devices trust. Public authorities don't issue
certificates for private addresses.

## Decision

* tintype makes **its own certificate authority** once (ECDSA P-256, 20
  years) in `/var/lib/tintype/tls`, and a **server certificate** from it
  for the Pi's private addresses and names (host name, `.local`,
  `localhost`, and `-tls-names`, e.g. a hosts-file name). The server
  certificate lasts 397 days (Apple's limit) and is renewed by itself 30
  days before it expires, or when the Pi's address changes.
* The authority is **name-constrained** (critical) to local names (the
  host's names, `.local`, `.localhost`, `.lan`, `.home.arpa`,
  `.internal`) and private address ranges: even with its key, nobody could
  make a certificate for a real website, so trusting it on a device risks
  nothing else.
* HTTPS on **port 443** (`-https`, "" turns it off), next to plain HTTP on
  8080, which keeps working. A page opened over HTTP checks, in the
  background, whether this device trusts the HTTPS address and, if so,
  moves there.
* **Settings › Secure connection** walks each device through trusting the
  authority once: a profile for iPhone and iPad (`/tls/tintype.mobileconfig`),
  the certificate for Mac, Android and Windows (`/tls/tintype-ca.crt`).

## Consequences

* Copying a photo works on devices that trust the authority; elsewhere the
  button says why and links to the setup.
* Each device needs the one-time setup; Firefox keeps its own certificates.
* Names added to `-tls-names` later must be under a local domain (the
  constraints are fixed when the authority is made); other names need a new
  authority, so the devices need setting up again.
* The authority's key lives on the Pi, readable by root only.

## Update 2026-10-05: an owner's own certificate

An owner with a domain can also give tintype a publicly trusted certificate
(`-tls-cert`/`-tls-key`, or `$TINTYPE_TLS_CERT`/`$TINTYPE_TLS_KEY`), for
example from Let's Encrypt through a DNS challenge, for a name in public DNS
pointing at the Pi's home address. tintype serves it to browsers asking for
a name it covers and the local authority's certificate to everything else
(addresses, local names), so both keep working. It re-reads the files when
they change: renewals need no restart. Getting and renewing the certificate
stays outside tintype (an ACME client of the owner's choice). The Secure
connection page offers the trusted address first: no certificate to install
on any device, and Android installs the app from it.
