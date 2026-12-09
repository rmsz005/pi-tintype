# Runbook: ocellus and tintype without root (sandboxed units)

Both services ran as root with no sandbox. Now each runs
as its own system user, in a systemd sandbox, and ocellus writes photos only
inside one directory (`OCELLUS_STILL_DIR`, default `/var/lib/tintype`).

## Order

1. ocellus first: in the ocellus repo, `make install` (a version whose unit
   sets `OCELLUS_TUNING_FILE`).
2. tintype second: in this repo, `make install`. Its setup script stops with
   an error if ocellus does not run as user `ocellus` yet, or if its unit
   does not set `OCELLUS_TUNING_FILE`.
3. The own certificate (acme.sh), once by hand (see below).

Why this order: the camera socket becomes group `ocellus`. tintype joins
that group. With the old ocellus (root) the socket is `root:root 0660` and
the new tintype cannot open it. And the colour profile moves out of
ocellus's environment:
the new ocellus reads it from `/var/lib/tintype/ocellus/tuning`. Between
steps 1 and 2 the old tintype still writes `/etc/ocellus/env`, which ocellus
also still reads: the profile stays. Step 2 moves it to the new file.

Do steps 1 and 2 between two photos. Until step 2 runs, the photo folders
still belong to root, so the new ocellus (user `ocellus`) cannot save a
photo. Run `tintype-setup` only through `make install`: it stops tintype,
and `make install` starts it again. Run alone, it leaves tintype stopped.

The Pi has no polkit or logind, and does not get them (RAM). So tintype,
without root, cannot restart a unit or reboot with `systemctl`. It asks for
an ocellus restart or a clean reboot with a file, and forces a reboot with
reboot(2).

No unit on the Pi runs as root. The units that act on a request
run as `tintype`, and systemd itself does the root part:

- `ocellus-restart.service`: removes the request file. `Conflicts=ocellus`
  stops ocellus first, `OnSuccess=ocellus` starts it again.
- `tintype-reboot.service`: removes the request file; `SuccessAction=reboot`.
- `net-watchdog.service` (dynamic user): exits with 10 to ask for a reboot.
  That exit is not restarted, the unit fails, and `FailureAction=reboot`
  reboots. No start limit, so no other exit can fail it.
- `pi-health` and `kernlog` (monitoring extra, dynamic users) read the
  journal through group `systemd-journal` and `vcgencmd` through group
  `video`. `pi-health` reads unit states over D-Bus (`monitoring.sh` stops if
  the Pi has no D-Bus).
- ocellus's udev rule names the CMA heap `linux,cma`; the root
  `dma-heap-alias.service` is removed on install.

Left as root on purpose: the install scripts (through the door), and
`journal-persist.service`, a boot step that links `/var/log/journal` and
flushes the journal.

## What changes on the Pi

ocellus (`make install` in ocellus):

- Group `ocellus` and system user `ocellus` (no shell, no home), member of
  group `video`.
- `/var/lib/ocellus` is owned by `ocellus`.
- New udev rule `/etc/udev/rules.d/60-ocellus-dma-heap.rules`:
  `/dev/dma_heap/*` group `video`, mode 0660. The Pi already has exactly
  that, so the rule changes nothing there. It is kept for images where the
  heaps are root-only.
- New `/etc/systemd/system/ocellus.service`: `User=ocellus`,
  `SupplementaryGroups=video`, `OCELLUS_STILL_DIR=/var/lib/tintype`,
  `OCELLUS_TUNING_FILE=/var/lib/tintype/ocellus/tuning`,
  `/run/ocellus` mode 0750 (group ocellus), sandbox options, write access
  only to `/run/ocellus`, `/var/lib/ocellus`, `/var/lib/tintype/photos`
  and `/var/lib/tintype/previews`.
- The colour profile: at start-up ocellus reads one name (like
  `ov5647_noir.json`) from `OCELLUS_TUNING_FILE` and uses it only if it is a
  file in `/usr/share/libcamera/ipa/rpi/vc4`. A bad name gives a warning in
  its log and libcamera's default profile.

tintype (`make install` here, runs `deploy/pi/scripts/tintype-setup`):

- Group `tintype` and system user `tintype` (no shell, no home), member of
  group `ocellus`.
- Every file under `/var/lib/tintype` that root owns becomes
  `tintype:tintype`. Files of other users (photos ocellus wrote) stay.
  Symbolic links and files with more than one hard link are not touched.
- `/var/lib/tintype/{photos,photos/thumbs,photos/previews,previews}`:
  `tintype:ocellus`, mode 2775 (setgid), so ocellus can write there.
- New `/var/lib/tintype/ocellus`: `tintype:ocellus`, mode 2750. tintype
  writes the colour profile's name to `tuning` in it (`tintype:ocellus`
  640); ocellus reads it.
- `/etc/ocellus` is root's (`root:root` 755) and `/etc/ocellus/env` too
  (`root:root` 644). An earlier tintype could write them (`root:tintype`
  775, `tintype:tintype` 644), so the setup does not trust what is in
  `env`:
  - A line `LIBCAMERA_RPI_TUNING_FILE=/usr/share/libcamera/ipa/rpi/vc4/<name>`
    with a safe name of a file there moves to
    `/var/lib/tintype/ocellus/tuning`, unless that file exists already.
  - Only lines `OCELLUS_CAMERA_WAIT=<digits>` stay. The setup names every
    other variable it drops (not the value): set it again by hand if you
    need it.
  - An `env` that ends up empty is removed. A link in place of `env` is
    removed, not followed.
  - A second run changes nothing.
- `/etc/tintype`: `root:tintype` 750. `hook.env` and `s3.env` stay root
  600 (systemd reads them as `EnvironmentFile=`, not tintype). The login
  token file (`TINTYPE_TOKEN_FILE`, if set and inside `/etc/tintype`)
  becomes `tintype:tintype` 600: tintype reads it itself and refuses a
  file that its group or others may read. The directory stays root's, and
  the unit makes `/etc` read-only for tintype.
- New `/etc/tintype/tls`: `root:tintype` 750, files in it `root:tintype`
  640. The own certificate lives here (see below). Root writes it; tintype
  only reads it.
- New `/etc/systemd/system/ocellus-restart.path` and
  `ocellus-restart.service` (root, enabled): when
  `/run/tintype/restart-ocellus` exists, the service removes it and runs
  `systemctl restart ocellus`. tintype writes that file to restart ocellus
  (new colour profile, self-healing). As root, tintype still runs
  `systemctl restart ocellus` itself.
- New `/etc/systemd/system/tintype.service`: `User=tintype`,
  `SupplementaryGroups=ocellus`, capabilities `CAP_NET_BIND_SERVICE` (:443)
  and `CAP_SYS_BOOT` (forced reboot), sandbox options, write access only to
  `/var/lib/tintype` and `/run/tintype`.
- New `/etc/systemd/system/tintype-reboot.path` and
  `tintype-reboot.service` (root, enabled): when `/run/tintype/reboot`
  exists, the service removes it and runs `systemctl reboot`. Self-healing
  writes that file for its clean reboot (as root, tintype still runs
  `systemctl reboot` itself). If the Pi still runs after the grace time
  (90 s), tintype syncs the disks and calls reboot(2), as before. The sysrq
  last resort no longer works in the sandbox.

By hand, once: the own certificate (only if a drop-in sets
`TINTYPE_TLS_CERT`). acme.sh runs as root (cron) and wrote the certificate
and key into `/var/lib/tintype/tls/own/`. That directory now belongs to
`tintype`, and root must not write there: a link that tintype puts in
place of a file would send root's write (or a `chown`) to any file on the
Pi. The certificate moves to `/etc/tintype/tls`, which root owns. Run as
root, after `make install`:

1. Make the two files once, with the owner and mode they must keep.
   acme.sh keeps both when a file already exists.

   ```sh
   for f in fullchain.pem key.pem; do
     [ -e /etc/tintype/tls/$f ] || install -o root -g tintype -m 640 /dev/null /etc/tintype/tls/$f
   done
   ```

2. Find the certificate's name with `acme.sh --list` (add `--ecc` below if
   its key is ECC). Then:

   ```sh
   acme.sh --install-cert -d <domain> \
     --fullchain-file /etc/tintype/tls/fullchain.pem \
     --key-file /etc/tintype/tls/key.pem
   ```

   Give no `--reloadcmd`, and never a `chown` in it. tintype reads the
   files again within 10 minutes of a renewal. acme.sh saves these paths
   for every renewal. Check that `Le_ReloadCmd` is empty in
   `/root/.acme.sh/<domain>*/<domain>.conf`.

3. Point tintype at the new files. In the drop-in in
   `/etc/systemd/system/tintype.service.d/` that sets `TINTYPE_TLS_CERT`
   (`systemctl cat tintype | grep TINTYPE_TLS_`), set:

   ```ini
   [Service]
   Environment=TINTYPE_TLS_CERT=/etc/tintype/tls/fullchain.pem
   Environment=TINTYPE_TLS_KEY=/etc/tintype/tls/key.pem
   ```

   Then `systemctl daemon-reload && systemctl restart tintype`.

4. Open the dashboard over HTTPS and check the certificate. Then remove the
   old copies: `rm -r /var/lib/tintype/tls/own`.

`tintype-setup` warns while the certificate is still under
`/var/lib/tintype`. Other drop-ins in
`/etc/systemd/system/tintype.service.d/` stay as they are.

## Checks after install

Run on the Pi as root:

```sh
systemctl show -p User --value ocellus tintype      # ocellus, tintype
systemctl is-active ocellus-restart.path tintype-reboot.path   # active, active
ls -l /run/ocellus/                                  # socket group ocellus
ls -l /dev/video* /dev/media* /dev/v4l-subdev* /dev/dma_heap/*   # group video
journalctl -u ocellus -u tintype -b --since -5min -p warning
systemctl cat tintype | grep -E 'TINTYPE_|ExecStart'  # paths outside /var/lib/tintype?
runuser -u tintype -- test -r /etc/tintype/tls/key.pem && echo key ok
runuser -u tintype -- test -w /etc/tintype/tls || echo tls not writable ok
stat -c '%U:%G %a %n' /etc/tintype /etc/tintype/tls /etc/tintype/tls/*   # root:tintype 750 / 640
stat -c '%U:%G %a %n' /etc/ocellus /etc/ocellus/*    # root:root 755 / 644
stat -c '%U:%G %a %n' /var/lib/tintype/ocellus /var/lib/tintype/ocellus/*   # tintype:ocellus 2750 / 640
journalctl -u ocellus -b | grep 'colour profile'     # the profile in /var/lib/tintype/ocellus/tuning
crontab -l | grep acme.sh; systemctl list-timers --all | grep -i acme   # root jobs: none write under /var/lib/tintype
```

Then, in the dashboard:

1. Take a photo. It, its thumbnail and its preview appear.
2. Change the colour profile. ocellus restarts, live video comes back.
3. Open the dashboard over HTTPS (:443).

Also check:

- Today's drop-ins set only environment variables, with no paths outside
  `/var/lib/tintype`. A future one that does (for example `-photos`) needs
  that path in `ReadWritePaths=` and, for photos, in `OCELLUS_STILL_DIR`.
- After the next certificate renewal, the key check above still says
  `key ok`.
- Restart by request: `journalctl -u ocellus-restart -b` shows a run for
  each colour profile change. "request not taken" in tintype's log means
  the path unit is not running.

## Rollback

The old units ran as root without a sandbox. Data owned by `tintype` or
`ocellus` stays readable for root. Only the files in `/etc` that tintype
could write must go back to root (step 5).

1. Write the old units (from `main` before this change) back:

   `/etc/systemd/system/ocellus.service`:

   ```ini
   [Unit]
   Description=ocellus - camera server: owns the camera (libcamera), serves stills, focus and H.264 on /run/ocellus/ocellus.sock
   After=dma-heap-alias.service
   Wants=dma-heap-alias.service

   [Service]
   ExecStart=/usr/local/bin/ocellus
   EnvironmentFile=-/etc/ocellus/env
   Environment=LIBCAMERA_LOG_LEVELS=*:WARN
   # Keeps the colour profile with an ocellus that reads it; an older one
   # ignores the line.
   Environment=OCELLUS_TUNING_FILE=/var/lib/tintype/ocellus/tuning
   RuntimeDirectory=ocellus
   StateDirectory=ocellus
   # Keep the default (true): ocellus prefixes its log lines with <3>/<4>/<6> priorities (ADR 0010).
   SyslogLevelPrefix=true
   Restart=always
   RestartSec=2
   # The camera is the reason this Pi exists: keep ocellus responsive under load.
   Nice=-5

   [Install]
   WantedBy=multi-user.target
   ```

   `/etc/systemd/system/tintype.service`:

   ```ini
   [Unit]
   Description=tintype - camera dashboard, settings, photos and timelapse
   After=ocellus.service network-online.target
   Wants=ocellus.service

   [Service]
   # Data in /var/lib/tintype (settings, change history, photos).
   ExecStart=/usr/local/bin/tintype -listen :8080 -rtsp :8554
   StateDirectory=tintype
   Restart=always
   RestartSec=3
   # stderr lines start with <3>/<4>/<6> priorities (ADR 0021); never false.
   SyslogLevelPrefix=true

   [Install]
   WantedBy=multi-user.target
   ```

   Or from the repos, at the commit before this change:
   `git show <commit>:deploy/systemd/ocellus.service` (ocellus) and
   `git show <commit>:deploy/pi/systemd/tintype.service` (tintype).

2. Restart:

   ```sh
   systemctl daemon-reload
   systemctl restart ocellus tintype
   ```

3. The ocellus binary checks STILL paths whatever the unit says. With the old
   unit its default (`/var/lib/tintype`) still holds, so photos keep
   working. To go back fully, install the ocellus release before
   this change.

4. A new tintype binary running as root restarts ocellus and reboots with
   `systemctl` again, so the path units are not needed but do no harm. The
   certificate can stay in `/etc/tintype/tls`: root reads it.

5. Give the files tintype could write back to root. Otherwise a tintype
   that runs as user `tintype` again (or anything running as that user)
   could change the environment of a root ocellus (for example
   `LD_PRELOAD`) and so run code as root:

   ```sh
   chown root:root /etc/ocellus && chmod 755 /etc/ocellus
   [ -f /etc/ocellus/env ] && chown root:root /etc/ocellus/env && chmod 644 /etc/ocellus/env
   chown root:root /etc/tintype /etc/tintype/tls && chmod 700 /etc/tintype /etc/tintype/tls
   chown root:root /etc/tintype/tls/* /etc/tintype/token 2>/dev/null
   chmod 600 /etc/tintype/tls/* /etc/tintype/token 2>/dev/null
   ```

   Use the token's real path if `TINTYPE_TOKEN_FILE` names another file.
   acme.sh keeps the new owner and mode at each renewal. The two
   `/etc/ocellus` lines are what `tintype-setup` does now; they do no harm.
   Never give `/etc/ocellus` back to tintype: a tintype that still writes
   the colour profile to `/etc/ocellus/env` then cannot change it. Set the
   profile as root instead, one name
   in `/var/lib/tintype/ocellus/tuning`, then `systemctl restart ocellus`.

6. Optional cleanup (not needed for the rollback):
   `systemctl disable --now ocellus-restart.path tintype-reboot.path`, then
   `rm /etc/systemd/system/ocellus-restart.path
   /etc/systemd/system/ocellus-restart.service
   /etc/systemd/system/tintype-reboot.path
   /etc/systemd/system/tintype-reboot.service
   /etc/udev/rules.d/60-ocellus-dma-heap.rules` and
   `systemctl daemon-reload`. Keep the users and groups: files still belong
   to them.
