# Storage layout, version 1

How tintype lays out the photos it copies to an S3-compatible bucket
(RFD 0010). This page is the whole contract: a reader (a backup job, a
timelapse service, a script) may rely on what's here and on nothing else in
tintype.

## Objects

```
<camera>/camera.json
<camera>/moves.json                                   (optional)
<camera>/plantings.json                               (optional)
<camera>/photos/<YYYY>/<MM>/<DD>/<name>.jpg
<camera>/photos/<YYYY>/<MM>/<DD>/<name>.json
<camera>/photos/<YYYY>/<MM>/<DD>/<name>.preview.jpg   (optional)
```

* `<camera>`: the camera's name (tintype's `-camera-name`, by default the
  Pi's host name). Several cameras can share a bucket, one folder each.
* `<name>`: the capture time in the camera's local time,
  `YYYYMMDD-HHMMSS`, with `-N` added if two photos share a second
  (`20261007-114200`, `20261007-114200-2`). `<YYYY>/<MM>/<DD>` are its first
  eight digits.
* `.jpg`: the photo exactly as taken, full size.
* `.preview.jpg` (optional, since 2026-10-08): a smaller copy, 1280x960 px
  since 2026-10-10 (before: about 1280 px wide, 1296x968 or 1440x1088), for
  timelapse players. It may come after the
  photo, or never (older photos, older tintype versions). Readers that only
  want photos ignore it: match `<name>.jpg` exactly.
* Thumbnails are not copied: make what you need from the photos.

A photo's `.jpg` is always written before its `.json`. A reader that finds a
`.jpg` without its `.json` should wait for it (or use the name for the
time).

## camera.json

```json
{ "layout": 1, "camera": "pi", "writer": "tintype v0.29.0" }
```

Rewritten each time tintype starts.

## <name>.json

```json
{
  "layout": 1,
  "name": "20261007-114200",
  "taken": 1791366120,
  "width": 2592,
  "height": 1936,
  "bytes": 1221974,
  "source": "timelapse",
  "profile": "day",
  "exposureUs": 9998,
  "gain": 1.2,
  "lux": 412,
  "colourTemp": 3900,
  "fav": false,
  "archived": false
}
```

| Field | Meaning |
|---|---|
| `layout` | This document's version. |
| `name` | As in the object name. |
| `taken` | Capture time, Unix seconds (use this, not the name, for time arithmetic: it has no time zone). |
| `width`, `height` | Pixels; may be missing on photos from before tintype recorded them. |
| `bytes` | Size of the `.jpg`. |
| `source` | `timelapse` (scheduled) or `manual`. |
| `profile` | The camera profile it was taken with (e.g. `day`, `night`); may be missing. |
| `exposureUs`, `gain`, `lux`, `colourTemp` | What the camera reported; any may be missing. |
| `fav` | Marked as a favourite on the camera. |
| `archived` | Archived on the camera (hidden from its gallery and timelapse). |

The `.json` is rewritten when `fav` or `archived` changes on the camera. A
photo deleted on the camera stays in the bucket. So does a photo the camera
removed because it keeps only N days: its copy in the bucket is
then the only one, and tintype never offers it as an orphan to clean up.

## moves.json

The move markers: the photos where something in the
scene was moved (a pot, the camera, a plant), found by tintype or marked by
hand, as one small object for the whole camera.

```json
{
  "layout": 1,
  "moves": [
    { "name": "20261002-201000", "taken": 1790964600, "by": "detected", "score": 15.11 },
    { "name": "20261008-211200", "taken": 1791489120, "by": "hand", "label": "big pot" }
  ]
}
```

| Field | Meaning |
|---|---|
| `layout` | This document's version. |
| `moves` | The markers, oldest first (`taken`, then `name`); `[]` when there are none. |
| `name` | The photo the marker belongs to, as in the object names: the **first** photo of the new arrangement. The photo before it is the last of the old one. |
| `taken` | That photo's capture time, Unix seconds (as in its `.json`). |
| `by` | `detected` (tintype found it) or `hand` (the owner added it). A marker the owner removed is not listed, and neither is one detection missed that he did not add. |
| `score` | Present when detection flagged the photo (always on `detected` markers, and on a `hand` marker the owner added where detection also found a move): how far above the camera's usual jump the change is (a robust z-score; markers are only made from 5 up). Compare scores only within one camera. |
| `label` | The owner's name for it ("pot", "camera", free text, 1 to 40 characters, no line breaks); missing when unnamed. |

How to read it:

* The object is **optional**: it is missing on a camera that never had a
  marker (or runs a tintype from before RFD 0015). Missing means no markers.
* It is **rewritten as a whole** whenever the markers change, which happens
  after the photos it names were copied: detection comes about an hour after
  the move (it needs the photos that follow), and the owner edits at any
  time. Read it again when you need current markers; its ETag changes
  exactly then. A marker's photo can be missing from the bucket (not copied
  yet, or deleted on the camera): ignore such a marker.
* Photos that tintype did not judge (manual photos, archived ones, a
  profile with fewer than 9 photos) have no detected markers; the owner can
  still mark any photo.
* The photos' own `.json` files do **not** change for markers.
* A marker is a point in time: "the arrangement changes here". Where a
  reader wants the stretches in between, they run from one marker to the
  photo before the next (a video that must not show a jump is cut at the
  markers).

## plantings.json

The plantings set on the camera, so a reader can count "Day N" as tintype does.

```json
{
  "version": 1,
  "day_start": "06:30",
  "plantings": [
    { "name": "A", "day1": "2026-10-01", "end": "2026-10-20" },
    { "name": "B", "day1": "2026-10-21", "end": "" }
  ]
}
```

* `day_start`: `HH:MM`, when a new day starts in the camera's local time;
  `""` = midnight.
* `day1`, `end`: `YYYY-MM-DD`. Day 1 is the day `day1` falls in (days start at
  `day_start`). `end` is the planting's last day; `""` = still running.
* `plantings` is `[]` when none is set.

Written when tintype starts and each time the days or plantings change; not
written again when the content is the same.

## Versions

New fields, and new optional objects like `.preview.jpg` or `moves.json`, can appear in
version 1 without notice; readers ignore what they don't know. Anything else (renamed or removed fields, a new object
layout) is a new version, written as `layout: 2`, and this page says how to
read both.
