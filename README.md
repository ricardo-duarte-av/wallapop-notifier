# wallapop-notifier

A long-lived Go daemon that watches [Wallapop](https://wallapop.com/) searches
and posts **new listings** and **price changes** into a Matrix room. Searches are
managed at runtime with `!wallapop` commands in that room.

It is the Wallapop twin of
[olx-notifier](https://github.com/ricardo-duarte-av/olx-notifier): same
architecture, same commands (with `!wallapop` instead of `!olx`), same storage
and notification behaviour.

## How it works

- Polls Wallapop's public search API (`api.wallapop.com/api/v3/search`, no auth)
  on an interval, newest first, following its `next_page` cursor and
  deduplicating results per search.
- Stores every ad it has seen per search in SQLite. On each poll:
  - an ad not seen before → **new**;
  - a seen ad whose price changed → **price change** (prices are kept in cents,
    so 9,99 € → 9,50 € counts);
  - otherwise → ignored.
- A newly added search is **seeded silently** on its first poll (all current ads
  stored, no messages) so adding a search never floods the room.
- Runs a Matrix client ([mautrix-go](https://github.com/mautrix/go)) in the same
  process for commands + output.

Each notification sends the ad's **main photo** with a caption (title, price,
location, a 🔒 marker if reserved, truncated description) and a link. Any
**additional photos** are posted as replies **in a thread** under that message.
Ads with no photo fall back to a text message. Images are re-uploaded to your
homeserver's media repo so they render inline in any client.

### Location

Unlike OLX, Wallapop searches are always centred on a point. The centre (and an
optional radius) is set once in the config and applies to every search; the
default is Madrid on `es.wallapop.com`.

## Build

Requires Go 1.27+ (mautrix-go v0.34 needs Go 1.26 or newer).

```sh
go build -o wallapop-notifier .
```

## Configure

Copy `config.example.yaml` to `config.yaml` and fill in your Matrix homeserver,
user id, access token and room id, and where to search:

```yaml
matrix:
  homeserver: "https://matrix.org"
  user_id: "@wallapopbot:matrix.org"
  access_token: "syt_..."
  room_id: "!abc:matrix.org"
wallapop:
  site: "https://es.wallapop.com"  # item links + request origin
  language: "es-ES"                # category names and Accept-Language
  latitude: 40.4168                # search centre
  longitude: -3.7038
  distance_km: 0                   # radius; 0 = Wallapop's default
poll:
  interval_seconds: 300   # minimum 30
  max_pages: 10           # pagination cap per search
  jitter_percent: 10      # spread each tick by ±this much (0-50, 0 disables)
db_path: "./wallapop.db"
```

The whole `wallapop:` section is optional. For Italy, for example, use
`site: "https://it.wallapop.com"`, `language: "it-IT"` and Italian coordinates.

`config.yaml` and `*.db` are gitignored.

Each poll waits `interval_seconds` ± `jitter_percent`, so the daemon does not
hit Wallapop on a perfectly regular beat. If every search fails in a cycle — an
outage, or Wallapop's CloudFront edge blocking this host — the bot posts a
warning to the room and posts again once polling recovers, so the silence is
never mistaken for "no new ads".

## Run

```sh
./wallapop-notifier -config config.yaml
```

## Docker

Each push builds a multi-arch image (`linux/amd64`, `linux/arm64`) and publishes
it to GHCR as `ghcr.io/ricardo-duarte-av/wallapop-notifier`, tagged with the
branch name, the commit sha, and `latest` on the default branch.

The container keeps all state in `/data`, which is meant to be a bind mount from
the host: you put `config.yaml` there, and the daemon writes `wallapop.db` next
to it. Set `db_path` accordingly:

```yaml
db_path: "/data/wallapop.db"
```

```sh
mkdir -p data
cp config.example.yaml data/config.yaml   # then fill it in, set db_path: /data/wallapop.db
docker run -d --name wallapop-notifier --restart unless-stopped \
  -v "$PWD/data:/data" ghcr.io/ricardo-duarte-av/wallapop-notifier:latest
```

Or with the bundled `docker-compose.yaml`:

```sh
docker compose up -d
docker compose logs -f
```

The image runs as uid `10001`, so the host directory must be writable by it
(`chown -R 10001:10001 data`) — otherwise uncomment `user:` in the compose file
and run as your own uid. `data/` is gitignored.

To build the image locally:

```sh
docker build -t wallapop-notifier .
```

## Matrix commands

Send these in the configured room. `!wp` works as a shorthand for `!wallapop`.

| Command | Description |
| --- | --- |
| `!wallapop add "<query>" <min> <max> <category_id>` | Add a search. Use `-` to skip a filter. |
| `!wallapop categories [term\|id]` | No arg lists the top-level sections; a number drills into that category's children; text searches by name. Use the id as `<category_id>`. |
| `!wallapop list` | List searches with their `#index`, state, filters and ad counts. |
| `!wallapop disable <index>` | Stop searching an entry (kept in the DB). |
| `!wallapop enable <index>` | Resume a disabled entry (silently re-baselines on next poll). |
| `!wallapop delete <index>` | Permanently delete an entry and its stored results. |
| `!wallapop` / `!wallapop help` | Show the command list. |

The `<index>` is the `#N` shown by `!wallapop list`. Disabling keeps the entry
and its stored ads but skips it while polling; enabling resets its baseline so
ads posted while it was disabled are absorbed silently rather than firing a
burst of notifications.

### Multi-user

Each search records the Matrix user who added it. By default users only see and
manage their own searches:

- `!wallapop list` shows only your searches; `disable`/`enable`/`delete` only
  work on searches you own.
- **Room moderators** (power level ≥ 50) see everyone's searches in
  `!wallapop list` (with the owner shown) and can `disable`/`enable`/`delete`
  any of them.

When a new listing or price change is found, the notification **pings the search
owner** (via an `m.mentions` mention at the end of the caption), so the right
person is notified.

Example — iPhones between 100 and 200 €, any category:

```
!wallapop add "iphone" 100 200 -
```

The four filters map to Wallapop API parameters `keywords`, `min_sale_price`,
`max_sale_price` and `category_id`. Category ids are Wallapop's numeric ids;
find them with `!wallapop categories` (names come in the configured
`language`).

## Tests

```sh
go test -short ./...                               # offline unit tests
go test ./internal/wallapop -run TestLiveSearch -v # hits the live Wallapop API
```
