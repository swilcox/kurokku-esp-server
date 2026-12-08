<p align="center">
  <img src="assets/kurokku-logo.svg" alt="クロック — Kurokku" width="640"/>
</p>

<h1 align="center">Kurokku ESP Server</h1>

<p align="center">
  <em><strong>クロック</strong> (kurokku) — the Japanese transliteration of <em>clock</em>.</em>
</p>

<p align="center">
  <a href="https://github.com/swilcox/kurokku-esp-server/actions/workflows/test.yml"><img alt="Tests" src="https://github.com/swilcox/kurokku-esp-server/actions/workflows/test.yml/badge.svg"></a>
  <a href="https://github.com/swilcox/kurokku-esp-server/actions/workflows/release.yml"><img alt="Release" src="https://github.com/swilcox/kurokku-esp-server/actions/workflows/release.yml/badge.svg"></a>
  <a href="https://github.com/swilcox/kurokku-esp-server/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/swilcox/kurokku-esp-server?display_name=tag&sort=semver"></a>
  <a href="https://github.com/swilcox/kurokku-esp-server/pkgs/container/kurokku-esp-server"><img alt="GHCR image" src="https://img.shields.io/badge/ghcr.io-kurokku--esp--server-2496ED?logo=docker&logoColor=white"></a>
  <img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/swilcox/kurokku-esp-server">
  <a href="https://github.com/swilcox/led-kurokku-esp"><img alt="Firmware: led-kurokku-esp" src="https://img.shields.io/badge/firmware-led--kurokku--esp-7ff0ff?logo=espressif&logoColor=white"></a>
</p>

HTTP server for managing ESP32-powered LED display devices. Serves widget instructions to polling **クロック** devices based on a playlist model with server-owned timing.

> **Companion firmware:** the ESP32 devices that poll this server run [**led-kurokku-esp**](https://github.com/swilcox/led-kurokku-esp). This repo is the brain; that one is the face.

## Quick Start

Run the published image from GHCR:

```bash
docker compose -f docker-compose.prod.yml up -d
```

Pin a specific release by setting `KUROKKU_IMAGE_TAG` (defaults to `latest`):

```bash
KUROKKU_IMAGE_TAG=v1.2.3 docker compose -f docker-compose.prod.yml up -d
```

The server will be available at `http://localhost:8080`.

### Optional: NOAA weather and alerts

Both compose files include an opt-in
[kurokku-noaa-weather](https://github.com/swilcox/kurokku-noaa-weather)
service. It feeds US temperature, humidity, conditions and NWS alerts for one
location into Valkey, using under 20 MB of RAM. It's a lightweight alternative
to [nalssi](https://github.com/swilcox/nalssi) when you need one place and no UI.

```bash
cp noaa-weather.example.yaml noaa-weather.yaml   # set slug, lat/lon, contact
docker compose -f docker-compose.prod.yml --profile weather up -d
```

Show the temperature with a message widget using
`"redis_key": "kurokku:weather:<slug>:temp"`. Alerts are picked up
automatically, as long as each playlist starts with an alert entry (see
[Alert Integration](#alert-integration)). Pin the feeder's version with
`KUROKKU_NOAA_IMAGE_TAG`.

## Configuration

### Environment Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `KUROKKU_LISTEN_ADDR` | `:8080` | HTTP listen address |
| `KUROKKU_REDIS_ADDR` | `localhost:6379` | Redis/Valkey address |
| `KUROKKU_LOW_PRIORITY_ALERT_CRON` | `*/15 * * * *` | When low-priority alerts are allowed to display |
| `KUROKKU_LOW_PRIORITY_THRESHOLD` | `3` | Alerts with `priority >= N` are gated by the cron above |
| `KUROKKU_TM1637_ALERT_SCROLL_SPEED_MS` | `150` | Scroll speed (ms/col) for alert text on tm1637 devices |
| `KUROKKU_TM1637_ALERT_REPEATS` | `3` | Number of times alert text repeats on tm1637 devices |

### Recommended Redis/Valkey Configuration

All state (device config, playlists, and ephemeral playlist cursors) lives in Redis. Persistence must be enabled or you'll lose device and playlist configuration on restart.

Both compose files run [Valkey](https://valkey.io/) (Redis-compatible) with these recommended settings:

```
# AOF persistence — logs every write, replayed on restart
appendonly yes
appendfsync everysec

# RDB snapshots as a secondary safety net
save 900 1
save 300 10
save 60 10000
```

`appendonly yes` with `appendfsync everysec` gives you at most 1 second of data loss on a crash — fine for a home server managing clock playlists. The RDB snapshots provide a fallback if the AOF file is ever corrupted.

If running Redis/Valkey outside of Docker, add these directives to your `redis.conf` or `valkey.conf`.

## Development

```bash
# Build and run locally (requires Go 1.25+ and a running Redis/Valkey instance)
go build -o kurokku-esp-server ./cmd/server
./kurokku-esp-server

# Or with Docker (builds from source, exposes Valkey on :6379)
docker compose -f docker-compose.dev.yml up --build
```

## API

### Device Polling

Used by ESP32 firmware:

```
GET  /api/v1/devices/{device_id}/instruction?display_type=max7219
POST /api/v1/devices/{device_id}/events   {"event": "next"}   # or "prev"
```

Events come from input on the device (e.g. a swipe on an amoled480). `next`
and `prev` move the device to the next or previous active playlist entry,
with a fresh duration; the device's next poll returns it. Responds 204.

### Admin CRUD

```
GET    /api/v1/admin/devices              # list all devices
GET    /api/v1/admin/devices/{device_id}  # get device
PUT    /api/v1/admin/devices/{device_id}  # create/update device
DELETE /api/v1/admin/devices/{device_id}  # delete device

GET    /api/v1/admin/playlists                # list all playlists
GET    /api/v1/admin/playlists/{playlist_id}  # get playlist
PUT    /api/v1/admin/playlists/{playlist_id}  # create/update playlist
DELETE /api/v1/admin/playlists/{playlist_id}  # delete playlist
```

### Example: Create a Playlist and Device

```bash
# Create a playlist that cycles: 10s weather alert check → 30s clock → 15s animation.
# The alert entry always goes first in a playlist.
curl -X PUT http://localhost:8080/api/v1/admin/playlists/living-room \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "Living Room",
    "entries": [
      {"id": "e1", "position": 0, "duration_secs": 10, "widget": {"type": "alert"}},
      {"id": "e2", "position": 1, "duration_secs": 30, "widget": {"type": "clock", "format_24h": true}},
      {"id": "e3", "position": 2, "duration_secs": 15, "widget": {"type": "animation", "animation": "pong"}}
    ]
  }'

# Register a device using that playlist
curl -X PUT http://localhost:8080/api/v1/admin/devices/esp32-001 \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "Living Room クロック",
    "display_type": "max7219",
    "location": "living room",
    "brightness": 8,
    "poll_ms": 5000,
    "playlist_id": "living-room"
  }'
```

### Remote Device Config

`syslog_host` and `tz` on a device are pushed to the firmware in the poll
response's `config` block, letting you change a deployed device's logging target
or timezone without re-flashing or serial re-provisioning (OTA replaces only the
firmware image and preserves NVS). The firmware persists them to NVS and applies
them live — no reboot. It also deduplicates, so the server returns the same
`config` on every poll without churning the device's flash.

```bash
curl -X PUT http://localhost:8080/api/v1/admin/devices/esp32-001 \
  -H 'Content-Type: application/json' \
  -d '{
    "display_type": "max7219",
    "poll_ms": 5000,
    "syslog_host": "192.168.1.50:5514",
    "tz": "CST6CDT,M3.2.0,M11.1.0"
  }'
```

Both fields are also editable from the device form in the admin UI. Omitting a
field (or leaving it blank in the form) leaves the device's current value
untouched. Sending `"syslog_host": ""` via the API explicitly disables syslog on
the device.

### Quiet Hours

Set `quiet_cron` on a device (admin form or JSON API) to turn its screen off on
a schedule. While the cron matches (server time, checked per minute like
playlist entry crons), every poll response carries `"display_off": true`. For
example, `* 23,0-6 * * *` is 23:00 to 06:59. amoled480 firmware turns the panel
off, and any button wakes it until a minute after the last input. LED firmware
ignores the field. An invalid expression never matches, so a typo can't leave
the screen dark; the device status panel shows it as "invalid cron".

### Sounds

amoled480 displays have a speaker. Upload sounds on the admin **Sounds** page
(or `POST /api/v1/admin/sounds`, multipart `file` plus optional `name`): 16-bit
PCM WAV, mono or stereo, at 8, 11.025, 16, 22.05, 24, 32, 44.1 or 48 kHz, up to
4 MB. Other formats are rejected with the reason; convert them first, e.g.
`afconvert -f WAVE -d LEI16@24000 -c 1 in.m4a out.wav` on macOS.

Any playlist entry can carry a sound (`sound_id` on the widget, the *Sound*
picker in the form). For amoled480 devices the instruction then includes
`"sound": "/api/v1/sounds/{id}.wav"`, which the device plays once as the entry
appears; LED displays never get the field. Set a device's `volume` (0-100; 0 is
silent) on its form or via the API and every poll response to that amoled480
device carries it. Left blank, the firmware's default (60) applies. Devices
don't play sounds during quiet hours.

### Message Widget Templates

`message` widgets can render server-side placeholders at poll time while still sending a normal `"type": "message"` instruction to devices.

Supported placeholders:

| Placeholder | Default output | Notes |
|-------------|----------------|-------|
| `{{date}}` | `Mon Jan 2` | Accepts a Go `time.Format` layout after `:` and optional timezone after `|` |
| `{{time}}` | `3:04 PM` | Accepts a Go `time.Format` layout after `:` and optional timezone after `|` |
| `{{datetime}}` | `Mon Jan 2 3:04 PM` | Accepts a Go `time.Format` layout after `:` and optional timezone after `|` |
| `{{now}}` | RFC3339 timestamp | Accepts a Go `time.Format` layout after `:` and optional timezone after `|` |
| `{{redis}}` | Redis key value | Uses the message widget's `redis_key` |

Timezone handling:

- No timezone suffix uses the server's local timezone.
- `|UTC` renders in UTC.
- `|America/Chicago` and other IANA timezone names are supported.
- Invalid timezone names are left unrendered so configuration mistakes are visible.

Examples:

```json
{
  "type": "message",
  "text": "Today is {{date:Mon Jan 2}}",
  "scroll_speed_ms": 50,
  "repeats": 2
}
```

```json
{
  "type": "message",
  "text": "Temp {{redis}} as of {{time:15:04}}",
  "redis_key": "kurokku:temperature"
}
```

```json
{
  "type": "message",
  "text": "UTC {{time:15:04|UTC}}  Chicago {{time:3:04 PM|America/Chicago}}"
}
```

If `redis_key` is set and the message text contains no placeholders, the existing behavior is preserved: the Redis value replaces the entire message text.

## Alert Integration

Alerts are stored as individual Redis keys at `kurokku:alert:<id>`, each containing a JSON object:

```json
{
  "id": "tornado-warning",
  "message": "TORNADO WARNING - Take shelter",
  "priority": 1,
  "display_duration": "15s",
  "delete_after_display": false
}
```

The server detects alert changes via Redis keyspace notifications and resets all device playlists to their alert widget position so alerts are displayed promptly. When multiple alerts are active, they are sorted by priority (lower = more urgent) and concatenated into a single scrolling message.

```bash
# Example: push a weather alert via redis-cli
redis-cli SET kurokku:alert:tornado-warning '{"id":"tornado-warning","message":"TORNADO WARNING - Take shelter","priority":1,"display_duration":"15s","delete_after_display":false}'
```

### Priority Scale

Alerts with `priority < KUROKKU_LOW_PRIORITY_THRESHOLD` always display. Alerts at or above the threshold only display when `KUROKKU_LOW_PRIORITY_ALERT_CRON` matches — so routine advisories (fog, frost, wind chill) don't crowd out more important content.

Both knobs can be overridden per-device via the `low_priority_alert_cron` and `low_priority_threshold` fields on `Device` (admin form or JSON API). Leave blank/null to inherit the server defaults.

The defaults (threshold `3`, cron `*/15 * * * *`) are aligned with the priority scale that [nalssi](https://github.com/swilcox/nalssi) assigns when writing to its `kurokku` Redis backend:

| Priority | Nalssi events (default mapping) | Default behavior |
|---------:|---------------------------------|------------------|
| 0 | tornado, tsunami, hurricane, typhoon, extreme wind, storm surge | always display |
| 1 | flash flood, severe thunderstorm, blizzard, ice storm | always display |
| 2 | flood, winter storm, high wind, excessive heat, fire weather | always display |
| 3 | wind chill, freeze, frost, heat advisory, wind advisory, dense fog | gated by cron |
| 4 | winter weather, special weather | gated by cron |
| 5 | anything else / unknown | gated by cron |

See the [nalssi README](https://github.com/swilcox/nalssi#kurokku-alert-priorities) for the full mapping and how to override it. Alerts pushed from other sources can use any integer priority you like — `0` is most urgent.

The nalssi weather service can push temperature data and weather alerts to kurokku automatically.
