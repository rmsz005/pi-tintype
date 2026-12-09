// tintype: the camera's web dashboard and brain. It owns the settings, photos
// and timelapse schedule, and talks to ocellus (which owns the camera hardware).
// Live video goes straight from tintype to browsers (fragmented MP4 over
// HTTP) and to RTSP players such as VLC.
//
// This file only builds the parts and connects them; see internal/.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rmsz005/pi-tintype/internal/api"
	"github.com/rmsz005/pi-tintype/internal/camera"
	"github.com/rmsz005/pi-tintype/internal/dashboards"
	"github.com/rmsz005/pi-tintype/internal/health"
	"github.com/rmsz005/pi-tintype/internal/hook"
	"github.com/rmsz005/pi-tintype/internal/live"
	"github.com/rmsz005/pi-tintype/internal/moves"
	"github.com/rmsz005/pi-tintype/internal/ocellus"
	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/presets"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
	"github.com/rmsz005/pi-tintype/internal/settings"
	"github.com/rmsz005/pi-tintype/internal/storage"
	"github.com/rmsz005/pi-tintype/internal/timelapse"
	"github.com/rmsz005/pi-tintype/internal/tlscert"
	"github.com/rmsz005/pi-tintype/web"
)

// version is set at build time: -ldflags "-X main.version=v1.2.3" (see Makefile).
var version = "dev"

var (
	showVersion  = flag.Bool("version", false, "print the version and exit")
	listenAddr   = flag.String("listen", ":8080", "dashboard HTTP address")
	httpsAddr    = flag.String("https", ":443", `dashboard HTTPS address ("" = no HTTPS)`)
	tlsDir       = flag.String("tls-dir", "/var/lib/tintype/tls", "the local certificate authority and the server certificate")
	tlsNames     = flag.String("tls-names", os.Getenv("TINTYPE_TLS_NAMES"), "more host names for the HTTPS certificate, comma-separated (e.g. a hosts-file name; default $TINTYPE_TLS_NAMES)")
	tlsCert      = flag.String("tls-cert", os.Getenv("TINTYPE_TLS_CERT"), "your own certificate (PEM, e.g. Let's Encrypt for your domain), served for the names it covers; re-read when renewed (default $TINTYPE_TLS_CERT)")
	tlsKey       = flag.String("tls-key", os.Getenv("TINTYPE_TLS_KEY"), "its private key (PEM; default $TINTYPE_TLS_KEY)")
	rtspAddr     = flag.String("rtsp", ":8554", "RTSP address for live video (VLC, ffmpeg, NVRs)")
	photoDir     = flag.String("photos", "/var/lib/tintype/photos", "photo directory")
	settingsPath = flag.String("settings", "/var/lib/tintype/settings.json", "settings file")
	// Copies of the photos in an S3-compatible bucket. The keys
	// come only from the environment ($AWS_ACCESS_KEY_ID,
	// $AWS_SECRET_ACCESS_KEY), never from a flag anyone can see in ps.
	s3Endpoint = flag.String("s3-endpoint", os.Getenv("AWS_ENDPOINT_URL"), "S3-compatible storage to copy photos to, e.g. https://s3.example.com (default $AWS_ENDPOINT_URL; empty = no copies)")
	s3Region   = flag.String("s3-region", envOr("AWS_REGION", "us-east-1"), "its region (Garage: garage; default $AWS_REGION)")
	s3Bucket   = flag.String("s3-bucket", os.Getenv("S3_BUCKET"), "the bucket (default $S3_BUCKET)")
	// A URL called before photos; the token only from the
	// environment ($TINTYPE_HOOK_TOKEN).
	archiveURL = flag.String("archive-url", os.Getenv("TINTYPE_ARCHIVE_URL"), "a viewer of the photos' copies in storage, {from} and {to} replaced by photo names, e.g. for long timelapses (default $TINTYPE_ARCHIVE_URL; empty = none)")
	hookURL    = flag.String("hook-url", os.Getenv("TINTYPE_HOOK_URL"), "a URL to POST to before photos, e.g. to pause a fan that shakes the camera (default $TINTYPE_HOOK_URL; empty = none)")
	hookBody   = flag.String("hook-body", envOr("TINTYPE_HOOK_BODY", `{"seconds":30}`), "the JSON body it's sent (default $TINTYPE_HOOK_BODY)")
	hookLead   = flag.Duration("hook-lead", envDuration("TINTYPE_HOOK_LEAD", 15*time.Second), "how long before a photo it's called (default $TINTYPE_HOOK_LEAD)")
	heal       = flag.Bool("heal", os.Getenv("TINTYPE_HEAL") == "1", "self-healing: restart ocellus, then reboot the Pi (at most once an hour; forced if a clean reboot hangs) when the camera keeps failing (default $TINTYPE_HEAL=1; RFD 0012)")
	cameraName = flag.String("camera-name", envOr("TINTYPE_CAMERA_NAME", hostname()), "this camera's folder in the bucket (default $TINTYPE_CAMERA_NAME, else the host name)")
	// Who may use the API: host names against DNS rebinding, and
	// origins besides the dashboard's own that may change things.
	allowedHosts   = flag.String("allowed-hosts", os.Getenv("TINTYPE_ALLOWED_HOSTS"), `more host names the dashboard is opened by, comma-separated (addresses, localhost, the host's names, its Tailscale name and the HTTPS names always work; "*" = any; default $TINTYPE_ALLOWED_HOSTS)`)
	hostCheck      = flag.String("host-check", envOr("TINTYPE_HOST_CHECK", api.HostReport), `an unknown host name: "report" (log it and let it pass), "enforce" (refuse it) or "off" (default $TINTYPE_HOST_CHECK, else report)`)
	trustedOrigins = flag.String("trusted-origins", os.Getenv("TINTYPE_TRUSTED_ORIGINS"), "other origins that may change settings and photos, comma-separated, e.g. https://cam.example.com for a reverse proxy (default $TINTYPE_TRUSTED_ORIGINS)")
	// An optional login token: the only layer that also stops
	// devices on the LAN. The secret only in a file, never in a flag.
	tokenFile  = flag.String("token-file", os.Getenv("TINTYPE_TOKEN_FILE"), "a file with a login token (one line, at least 16 characters, mode 600; make one with: head -c 24 /dev/urandom | base64 > token) that every change then needs; read again when it changes (default $TINTYPE_TOKEN_FILE; empty = no token)")
	tokenReads = flag.Bool("token-reads", os.Getenv("TINTYPE_TOKEN_READS") == "1", "with -token-file: photos, live video and every other read need the token too (default $TINTYPE_TOKEN_READS=1)")
)

func main() {
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	log.SetFlags(0) // journald adds timestamps
	switch *hostCheck {
	case api.HostReport, api.HostEnforce, api.HostOff:
	default:
		sdlog.Fatalf("-host-check %q: want report, enforce or off", *hostCheck)
	}
	if *tokenFile != "" {
		if _, err := api.ReadToken(*tokenFile); err != nil {
			sdlog.Fatalf("-token-file: %v", err)
		}
		sdlog.Infof("api: login token on (reads need it too: %v)", *tokenReads)
	}

	store, err := settings.Load(*settingsPath)
	if err != nil {
		sdlog.Fatalf("settings: %v", err)
	}
	library, err := photos.Open(*photoDir)
	if err != nil {
		sdlog.Fatalf("photos: %v", err)
	}
	// Moves of the scene: the markers, and the detector that looks
	// at each new timelapse photo in the background.
	markers := moves.Open(filepath.Join(*photoDir, "moves.json"))
	detector := moves.NewRunner(library, markers, filepath.Join(*photoDir, "moves-cache.json"))
	detector.Enabled = func() bool { return store.Get().Moves.Detect }
	store.Subscribe("moves", func(old, cur settings.Settings) error {
		if cur.Moves.Detect && !old.Moves.Detect {
			detector.Kick()
		}
		return nil
	})
	ocellusClient := &ocellus.Client{}
	cam := camera.New(ocellusClient, store)

	// Taking a photo into the library = the library names and records it,
	// the camera shoots it.
	// The camera's health: checked on its own every few minutes,
	// and by every photo.
	checker := &health.Checker{Wake: ocellusClient.Wake, StatePath: filepath.Join(filepath.Dir(*settingsPath), "heal.json")}
	capture := func(source string) (photos.Photo, error) {
		p, err := library.Capture(source, func(jpegPath, thumbPath, previewPath string) (photos.Shot, error) {
			st, profile, err := cam.Still(jpegPath, thumbPath, previewPath, photos.PreviewWidth, photos.PreviewHeight)
			return photos.Shot{
				Width: st.Width, Height: st.Height, ExposureUs: st.ExposureUs, Gain: st.Gain, Lux: st.Lux,
				ColourTemp: st.ColourTemp, ColourGains: st.ColourGains, Sharpness: st.Sharpness, Ms: st.Ms, PreviewWidth: st.PreviewWidth, PreviewHeight: st.PreviewHeight,
				Profile: profile,
			}, err
		})
		checker.RecordPhoto(err)
		if err == nil && source == "timelapse" {
			detector.Kick() // judged in the background; never waited for
		}
		return p, err
	}
	schedule := timelapse.New(store, func() (photos.Photo, error) { return capture("timelapse") }, library.Remove)
	// Start the camera a few seconds early: exposure settles before the slot
	// (it takes ~1.5 s from cold), so each photo is taken on time.
	schedule.WarmUp(4*time.Second, func() {
		if err := cam.Wake(); err != nil {
			sdlog.Warnf("timelapse: warm-up: %v", err)
		}
	})

	bridge, err := live.Start(*rtspAddr, ocellusClient)
	if err != nil {
		sdlog.Fatalf("rtsp: %v", err)
	}
	// HTTPS with a local certificate authority (ADR 0018).
	var certs *tlscert.Manager
	if *httpsAddr != "" {
		if certs, err = tlscert.Open(*tlsDir, strings.Split(*tlsNames, ",")); err != nil {
			sdlog.Warnf("https: %v (HTTPS off)", err)
			certs = nil
		} else if *tlsCert != "" {
			if err := certs.UseOwn(*tlsCert, *tlsKey); err != nil {
				sdlog.Warnf("https: %v (using only the local certificate)", err)
			}
		}
	}
	var copies *storage.Uploader
	if cfg := (storage.Config{Endpoint: *s3Endpoint, Region: *s3Region, Bucket: *s3Bucket,
		AccessKey: os.Getenv("AWS_ACCESS_KEY_ID"), SecretKey: os.Getenv("AWS_SECRET_ACCESS_KEY"), Camera: *cameraName}); cfg.Ready() {
		copies = storage.New(cfg, library, filepath.Join(filepath.Dir(*settingsPath), "storage.json"), version)
		// Older photos wait while someone watches live.
		copies.Busy = func() bool {
			st, err := cam.Status()
			return err == nil && st["viewers"] != "" && st["viewers"] != "0"
		}
		copies.Marks = markers
		copies.Plantings = store.Get
	} else if *s3Endpoint != "" {
		sdlog.Warnf("storage: %s set but the bucket, keys or camera name are missing: no copies", *s3Endpoint)
	}
	// Keep N days of timelapse photos on the camera: older ones
	// go only once their copy in storage is verified; never without copies.
	keep := storage.NewExpiry(copies, library, filepath.Join(filepath.Dir(*settingsPath), "keep.json"),
		func() int { return store.Get().Retention.KeepDays })
	keep.Busy = func() bool {
		if st, err := cam.Status(); err == nil && (st["running"] == "1" || (st["viewers"] != "" && st["viewers"] != "0")) {
			return true
		}
		return library.Stats().Capturing
	}
	var beforePhoto *hook.Hook
	if *hookURL != "" {
		beforePhoto = &hook.Hook{URL: *hookURL, Body: *hookBody, Token: os.Getenv("TINTYPE_HOOK_TOKEN"), Lead: *hookLead}
		// Or tokens from an OAuth2 token endpoint (client credentials), from
		// the environment only: the secret stays out of the process list.
		if u := os.Getenv("TINTYPE_HOOK_TOKEN_URL"); u != "" {
			beforePhoto.Token = ""
			beforePhoto.Auth = &hook.ClientCredentials{URL: u, ID: os.Getenv("TINTYPE_HOOK_CLIENT_ID"),
				Secret: os.Getenv("TINTYPE_HOOK_CLIENT_SECRET"), Scope: os.Getenv("TINTYPE_HOOK_SCOPE"),
				Audience: os.Getenv("TINTYPE_HOOK_AUDIENCE"), Resource: os.Getenv("TINTYPE_HOOK_RESOURCE")}
			// The token ahead of each photo, so the call doesn't wait for it.
			schedule.Before(*hookLead+30*time.Second, func() {
				if store.Get().Hook.Timelapse {
					beforePhoto.Warm()
				}
			})
			beforePhoto.Warm()
			sdlog.Infof("hook: tokens from %s (client %s)", u, beforePhoto.Auth.ID)
		}
		// Timelapse photos: lead before the slot (the photo is on time
		// whatever the hook does).
		schedule.Before(*hookLead, func() {
			if store.Get().Hook.Timelapse {
				beforePhoto.Fire("timelapse")
			}
		})
		sdlog.Infof("hook: before photos, %s before: %s", *hookLead, beforePhoto.Info().Where)
	}
	server, err := api.New(api.Deps{
		Version:    version,
		Settings:   store,
		Camera:     cam,
		Photos:     library,
		Capture:    capture,
		Timelapse:  schedule,
		Dashboards: dashboards.New(),
		Web:        web.Files,
		LiveMP4:    bridge.ServeMP4,
		Presets:    presets.NewPreviews(filepath.Join(filepath.Dir(*settingsPath), "previews"), cam, store),
		HTTPSPort:  port(*httpsAddr),
		HTTPPort:   port(*listenAddr),
		Copies:     copies,
		Keep:       keep,
		Hook:       beforePhoto,
		Health:     checker,
		ArchiveURL: *archiveURL,
		Moves:      markers,
		Guard: api.Guard{HostCheck: *hostCheck, AllowedHosts: list(*allowedHosts), TLSNames: list(*tlsNames),
			TrustedOrigins: list(*trustedOrigins), TokenFile: *tokenFile, TokenReads: *tokenReads},
	})
	if err != nil {
		sdlog.Fatalf("dashboard files: %v", err)
	}

	go cam.Run()
	go schedule.Run()
	// Not while the camera is in use; routine checks not when a photo is due (the photo is the check).
	checker.Busy = func() bool {
		if st, err := cam.Status(); err == nil && st["running"] == "1" {
			return true
		}
		return library.Stats().Capturing
	}
	checker.Due = func() bool {
		next := schedule.State().NextRun
		return next > 0 && time.Until(time.Unix(next, 0)) < 90*time.Second
	}
	if *heal {
		checker.Heal = health.NewHealer().Do
		sdlog.Infof("health: self-healing on (restart ocellus, then reboot at most once an hour; a forced reboot if the clean one hangs)")
	}
	lastPhoto := time.Now()
	if list, _ := library.List(); len(list) > 0 {
		lastPhoto = time.Unix(list[0].Taken, 0)
	}
	checker.SeedLastPhoto(lastPhoto)
	go checker.Run()
	go library.Backfill()
	go library.MakePreviews()
	// A normal stop (systemctl stop/restart) lets the copies save their
	// record first.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	// Not while a photo is being taken or the camera is wanted.
	detector.Busy = func() bool {
		if st, err := cam.Status(); err == nil && st["running"] == "1" {
			return true
		}
		return library.Stats().Capturing
	}
	go detector.Run(ctx)
	go keep.Run(ctx)
	copiesDone := make(chan struct{})
	if copies != nil {
		go func() { copies.Run(ctx); close(copiesDone) }()
	} else {
		close(copiesDone)
	}
	go func() {
		<-ctx.Done()
		select {
		case <-copiesDone:
		case <-time.After(5 * time.Second):
		}
		sdlog.Infof("tintype: stopped")
		os.Exit(0)
	}()
	if certs != nil {
		server.TLS = certs
		go certs.Watch()
		go func() {
			sdlog.Infof("https: on %s", *httpsAddr)
			if err := server.ListenAndServeTLS(*httpsAddr, certs.Config()); err != nil {
				sdlog.Errorf("https: %v", err)
			}
		}()
	}
	sdlog.Infof("tintype %s on %s, live bridge on %s", version, *listenAddr, *rtspAddr)
	sdlog.Fatalf("%v", server.ListenAndServe(*listenAddr))
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envDuration(name string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(name)); err == nil {
		return d
	}
	return def
}

// list is a comma-separated flag's items, without blanks.
func list(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func hostname() string {
	h, _ := os.Hostname()
	return h
}

// port is the port of an address like ":443" (0 if none).
func port(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}
