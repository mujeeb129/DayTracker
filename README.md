# daytrack

A self-hosted daily timetable you can actually keep. Build a weekly template
once, let it generate each day, tick blocks off as you go, and get analytics
that tell you which parts of your plan survive contact with reality.

Go + Postgres backend, installable PWA frontend, one binary, one compose file.

- **Plan** — a weekly template of time blocks (title, times, weekdays,
  category, tags, required/optional). Each day is generated from the active
  template; ad-hoc entries slot in alongside.
- **Track** — done / partial / skipped / missed per block, plus minutes actually
  spent, a 1–5 mood and energy rating, and a note. Days get their own note and
  ratings too.
- **Analyse** — completion trend, streaks, per-category and per-tag breakdowns,
  day-of-week and time-of-day patterns, a year heatmap, planned-vs-actual
  minutes, CSV/JSON export.
- **Remind** — a push when a block starts and a nudge if it is still open when it
  ends, over ntfy, Telegram or a plain webhook, plus an end-of-day summary.

---

## Quick start on the home server

```bash
git clone <this repo> daytrack && cd daytrack
cp .env.example .env

# fill in the two required secrets
sed -i "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$(openssl rand -base64 24)|" .env
sed -i "s|^DAYTRACK_JWT_SECRET=.*|DAYTRACK_JWT_SECRET=$(openssl rand -hex 32)|" .env

# set your username, a first password, and the bind address
$EDITOR .env

docker compose up -d --build
docker compose logs -f app     # wait for "daytrack listening"
```

Open `http://<host>:8080`, sign in, and go to **Plan** to build your week.

Once you have signed in successfully, blank `DAYTRACK_ADMIN_PASSWORD` in `.env`
and run `docker compose up -d` again — the stored hash is what authenticates
from then on, and there is no reason to leave a plaintext password on disk.

### Reaching it over Tailscale

The compose file binds to `127.0.0.1` by default. To make it a tailnet-only
service, point it at the machine's tailnet address:

```bash
tailscale ip -4                          # e.g. 100.101.102.103
echo "DAYTRACK_BIND=100.101.102.103" >> .env
docker compose up -d
```

Now `http://100.101.102.103:8080` works from any device on your tailnet and
nothing else on the LAN can see it.

For a real hostname and HTTPS (which also makes the PWA installable on iOS and
lets you set `DAYTRACK_COOKIE_SECURE=true`):

```bash
tailscale serve --bg 8080
# https://turtlehs1.<your-tailnet>.ts.net
```

### Installing the app on your phone

Open the URL in Chrome or Safari and choose "Add to home screen". It runs
standalone, caches its shell for instant start, and keeps working on a flaky
connection (the data itself always comes from the server).

---

## How the model works

**Templates → days → entries.** A *template* is a named weekly plan. Exactly one
template is active at a time, and it is what new days are generated from. A
*block* inside a template repeats on chosen weekdays. When you open a day (or the
scheduler rolls past midnight) each matching block becomes an *entry* — a
concrete, trackable row for that date.

Entries are independent of the template once created, so editing your template
never rewrites history. **Sync plan** on a day re-applies the active template:
it adds blocks that are missing and removes generated ones that no longer belong
— but only if you never touched them. Anything with a status, a note, logged
minutes or a rating stays put.

**Completion rate** counts required entries only. `done` scores 1, `partial`
scores 0.5, and `skipped` drops out of the denominator entirely — a block you
consciously called off shouldn't read as a failure. Optional blocks are tracked
but never drag the number down.

**Streaks** count consecutive days at or above `DAYTRACK_STREAK_THRESHOLD`
(default 80%). Days with nothing required are neutral: they neither extend nor
break a run. A streak stays "current" only if the last scored day was today or
yesterday.

**Missed** is applied automatically: an entry still pending
`DAYTRACK_MISSED_GRACE` after its end time (default an hour) flips to missed, so
analytics do not fill up with permanently-open rows. Blocks that cross midnight
(`23:00–01:00`) are handled — the end is treated as the next day.

---

## Reminders

Set any one of these in `.env` and restart. The first channel that accepts a
message wins, so you can keep a webhook as a fallback behind ntfy.

| Channel  | Variables | Notes |
|---|---|---|
| ntfy     | `DAYTRACK_NTFY_URL`, `DAYTRACK_NTFY_TOKEN` | Simplest. Self-host, or use `ntfy.sh/<unguessable-topic>` and subscribe from the phone app. |
| Telegram | `DAYTRACK_TELEGRAM_TOKEN`, `DAYTRACK_TELEGRAM_CHAT_ID` | Token from @BotFather, chat id from @userinfobot. Needs outbound HTTPS. |
| Webhook  | `DAYTRACK_WEBHOOK_URL` | JSON POST. Wire it into Home Assistant, Gotify, n8n, whatever. |

**Settings → Send test** confirms the wiring, and the same tab shows a log of
every reminder attempted with its result. Per-block switches control whether a
block pings at its start, nudges when still open at its end, or stays silent.

Every notification is claimed in the database before it is sent, so a restart or
an overlapping tick can never fire the same reminder twice. A restart after a
long outage will not replay a backlog either — the scheduler looks back at most
15 minutes.

---

## Configuration

| Variable | Default | What it does |
|---|---|---|
| `DATABASE_URL` | — | Postgres DSN. Required. |
| `DAYTRACK_JWT_SECRET` | — | Session signing key, ≥32 chars. Required. |
| `DAYTRACK_ADDR` | `0.0.0.0:8080` | Listen address *inside* the container. |
| `DAYTRACK_ADMIN_USER` | `admin` | The account username. |
| `DAYTRACK_ADMIN_PASSWORD` | — | Creates the account on first boot; resets it on later boots. Blank after setup. |
| `DAYTRACK_TZ` | `UTC` | Defines when "today" starts and when reminders fire. |
| `DAYTRACK_TOKEN_TTL` | `720h` | Session lifetime. |
| `DAYTRACK_STREAK_THRESHOLD` | `0.8` | Completion rate a day needs to hold a streak. |
| `DAYTRACK_MISSED_GRACE` | `60m` | Delay before a pending entry becomes missed. |
| `DAYTRACK_DAILY_SUMMARY_AT` | `21:30` | Local time for the daily summary. Empty disables. |
| `DAYTRACK_SCHEDULER` | `true` | Set false to run an API-only replica. |
| `DAYTRACK_SCHEDULER_TICK` | `1m` | How often reminders are checked. |
| `DAYTRACK_COOKIE_SECURE` | `false` | Set true when serving over HTTPS. |

---

## API

Everything the PWA does goes through a plain REST API under `/api/v1`, so a
native client (a Flutter app, a shell script, a Home Assistant sensor) is a
first-class citizen. Authenticate once and send the returned token as
`Authorization: Bearer <token>`; the browser uses the same token in an
HttpOnly cookie.

```bash
TOKEN=$(curl -sS -X POST http://localhost:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"radon","password":"..."}' | jq -r .token)

curl -sS -H "Authorization: Bearer $TOKEN" \
  http://localhost:8080/api/v1/days/today | jq
```

| Method & path | Purpose |
|---|---|
| `POST /auth/login` · `POST /auth/logout` · `GET /auth/me` · `POST /auth/password` | Session and account |
| `GET /days/{date}` | The day with its entries and stats. `{date}` may be `today`. Generates from the active template unless `?generate=false` |
| `PATCH /days/{date}` | Day note, mood, energy |
| `POST /days/{date}/regenerate` | Re-apply the active template to that day |
| `GET /days/{date}/range?days=7` | Several consecutive days at once |
| `POST /entries` · `PATCH /entries/{id}` · `DELETE /entries/{id}` | Entries. PATCH is partial — send only what changes |
| `GET/POST /categories` · `PATCH/DELETE /categories/{id}` | Categories |
| `GET/POST /templates` · `PATCH/DELETE /templates/{id}` | Templates |
| `POST /templates/{id}/activate` · `POST /templates/{id}/duplicate` | Template actions |
| `POST /templates/{id}/blocks` · `PATCH/DELETE /blocks/{id}` | Template blocks |
| `GET /analytics?days=30` | The full report: summary, daily series, categories, tags, weekdays, hours, streaks |
| `GET /analytics/heatmap?days=365` | `{date: rate}` for calendar views |
| `GET /export.csv` · `GET /export.json` | Raw data, `?from=&to=` or `?days=` |
| `GET /notifications` · `POST /notifications/test` | Reminder log and a test push |
| `GET /healthz` | Liveness, unauthenticated |

Times are `"HH:MM"`, dates are `"YYYY-MM-DD"`, weekdays are `0`–`6` with Sunday
at 0. Statuses are `pending`, `done`, `partial`, `skipped`, `missed`.

---

## Day-to-day operations

```bash
make up          # build and start
make logs        # tail the app
make backup      # pg_dump into ./backups
make restore FILE=backups/daytrack-20260827-1930.dump
make down        # stop, keeping the data volume
```

A nightly backup is one cron line on the host:

```cron
15 3 * * * cd /srv/daytrack && make backup && find backups -name '*.dump' -mtime +30 -delete
```

### Trying it with sample data

To see what the Insights tab looks like before you have real history:

```bash
make seed PASS='your-password' DAYS=60
```

That creates a "Demo week" template and logs a couple of months of plausible,
deliberately uneven history. Delete the template afterwards and the entries stay
— use a fresh database if you want a truly clean start.

---

## Development

```bash
go test ./...                    # unit tests for the scoring and streak logic
go vet ./...
make build                       # bin/daytrack
make smoke PASS='...'            # exercise the whole API against a running server
```

The PWA is embedded into the binary with `go:embed`, so `go build` is the whole
frontend build step — no npm, no bundler. Edit `web/app/*` and rebuild.

Migrations live in `internal/migrations/*.sql`, are embedded too, and are applied
in filename order at boot inside a transaction each. To add one, drop in
`0002_whatever.sql`; already-applied files are recorded in `schema_migrations`
and never re-run.

### A note on `go.mod`

`go.mod` carries `replace` directives pointing `golang.org/x/*` at the official
Go team GitHub mirrors — identical code, but reachable from build networks that
cannot resolve Google's vanity domain. If your build host can reach
`proxy.golang.org`, you can drop that block and run `go mod tidy`.

---

## Security

Single account, bcrypt-hashed password (cost 12), HS256 session token in an
HttpOnly `SameSite=Lax` cookie. The PWA ships a strict CSP with no external
origins, and Postgres is never published on the host — only the app container
reaches it.

That is the right amount of hardening for a service behind a tailnet, and not
enough to put on the open internet by itself. If you do expose it, put it behind
a reverse proxy with TLS and set `DAYTRACK_COOKIE_SECURE=true`.
