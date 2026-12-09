#!/bin/sh
# Runs a command against a throwaway local tintype (no camera: ocellus isn't there,
# which the dashboard shows as such). The dashboard URL is appended to the
# command's arguments:  tools/with-local-tintype.sh node tools/smoke.mjs
set -u
# Only this repository is built: a go.work file in a parent folder is ignored.
export GOWORK=off
# Ports of its own each run: a run that crashed and left a tintype behind
# doesn't break the next one.
port=$(( 20000 + $$ % 20000 )); rtsp=$(( port + 1 ))
d=$(mktemp -d)
trap 'kill "$pid" 2>/dev/null; wait "$pid" 2>/dev/null; rm -rf "$d"' EXIT
go build -o "$d/tintype" ./cmd/tintype || exit 1
# Example photos for the gallery tests: 6 two days ago, 4 yesterday (tiny JPEGs).
mkdir -p "$d/photos/thumbs"
echo "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAA0JCgsKCA0LCgsODg0PEyAVExISEyccHhcgLikxMC4pLSwzOko+MzZGNywtQFdBRkxOUlNSMj5aYVpQYEpRUk//2wBDAQ4ODhMREyYVFSZPNS01T09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT0//wAARCABIAGADASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwDCooorAyCiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooAKKKKACiiigAooooA//Z" | base64 -d > "$d/sample.jpg"
# They're timelapse photos (the player shows their previews, or the photo itself).
mkdir -p "$d/photos/meta"
# Two days before today (6 photos) and yesterday (4): all in the past, whatever the time.
older=$(date -v-2d +%Y%m%d 2>/dev/null || date -d "2 days ago" +%Y%m%d)
newer=$(date -v-1d +%Y%m%d 2>/dev/null || date -d yesterday +%Y%m%d)
for day in "$older" "$newer"; do
  for t in 080000 090000 100000 110000 120000 130000; do
    [ "$day" = "$newer" ] && [ "$t" -gt 110000 ] && continue
    cp "$d/sample.jpg" "$d/photos/$day-$t.jpg"; cp "$d/sample.jpg" "$d/photos/thumbs/$day-$t.jpg"
    # two of them in another period (the player's period colours and Include)
    if [ "$day" = "$older" ] && [ "$t" -ge 120000 ]; then echo '{"source":"timelapse","profile":"night"}'; else echo '{"source":"timelapse"}'; fi > "$d/photos/meta/$day-$t.json"
  done
done
# Move markers for the player tests: a hand-made one named "pot", a
# detected one, and a detected one the owner removed. Detection is switched
# off in the settings, so what it would find in these identical pictures
# doesn't replace what is seeded here.
epoch() { date -j -f %Y%m%d-%H%M%S "$1" +%s 2>/dev/null || date -d "$(echo "$1" | sed 's/\(....\)\(..\)\(..\)-\(..\)\(..\)\(..\)/\1-\2-\3 \4:\5:\6/')" +%s; }
cat > "$d/photos/moves.json" <<JSON
{"version":1,"photos":{
 "$older-100000":{"taken":$(epoch "$older-100000"),"edit":"add","label":"pot"},
 "$older-090000":{"taken":$(epoch "$older-090000"),"score":9.2,"edit":"remove"},
 "$newer-090000":{"taken":$(epoch "$newer-090000"),"score":12.4}}}
JSON
echo '{"moves":{"detect":false}}' > "$d/settings.json"
TINTYPE_ARCHIVE_URL="https://archive.example/timelapse?from={from}&to={to}" "$d/tintype" -listen 127.0.0.1:$port -https "" -rtsp 127.0.0.1:$rtsp -photos "$d/photos" -settings "$d/settings.json" >"$d/log" 2>&1 &
pid=$!
for _ in $(seq 50); do
  curl -sf -o /dev/null http://127.0.0.1:$port/api/state && break
  sleep 0.2
done
"$@" http://127.0.0.1:$port/
rc=$?
[ $rc -eq 0 ] || { echo "--- tintype log:"; cat "$d/log"; }
exit $rc
