#!/usr/bin/env python3
"""Populate daytrack with a few weeks of plausible history.

Useful for kicking the tyres on the Insights view before you have real data.
It creates a weekly template, generates every day in the window, and logs
statuses with a realistic bias — mornings hold up, late evenings slip, and
weekends look different from weekdays.

    python3 scripts/seed_demo.py --base http://localhost:8080 \
        --user admin --password 'your-password' --days 60

Only touches the account you sign in as. Safe to re-run: it reuses its own
template and leaves entries you have already logged alone unless --overwrite.
"""

import argparse
import datetime as dt
import json
import random
import sys
import urllib.error
import urllib.request

TEMPLATE_NAME = "Demo week"

BLOCKS = [
    # title,            start,   end,     days (0=Sun..6=Sat),  category,     tags,             required, reliability
    ("Wake + stretch",  "06:30", "06:50", [1, 2, 3, 4, 5],      "Fitness",    ["morning"],      True,  0.86),
    ("Gym",             "07:00", "08:00", [1, 3, 5],            "Fitness",    ["health"],       True,  0.72),
    ("Deep work",       "09:30", "12:00", [1, 2, 3, 4, 5],      "Deep work",  ["focus"],        True,  0.80),
    ("Lunch + walk",    "13:00", "13:45", [1, 2, 3, 4, 5],      "Rest",       [],               False, 0.90),
    ("Shallow work",    "14:30", "17:30", [1, 2, 3, 4, 5],      "Deep work",  ["email"],        True,  0.78),
    ("Reading",         "21:00", "21:45", [0, 1, 2, 3, 4, 5, 6], "Learning",  ["books"],        True,  0.55),
    ("Side project",    "21:45", "23:00", [1, 2, 4],            "Learning",   ["side-project"], True,  0.42),
    ("Long ride",       "08:00", "11:00", [6],                  "Fitness",    ["health"],       True,  0.70),
    ("Chores",          "11:00", "12:30", [0],                  "Chores",     [],               True,  0.65),
]


class Client:
    def __init__(self, base):
        self.base = base.rstrip("/")
        self.token = None

    def call(self, method, path, body=None):
        url = f"{self.base}/api/v1{path}"
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(url, data=data, method=method)
        if data:
            req.add_header("Content-Type", "application/json")
        if self.token:
            req.add_header("Authorization", f"Bearer {self.token}")
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:
                raw = resp.read()
                return json.loads(raw) if raw else None
        except urllib.error.HTTPError as e:
            detail = e.read().decode(errors="replace")[:200]
            raise SystemExit(f"{method} {path} failed: HTTP {e.code} {detail}")
        except urllib.error.URLError as e:
            raise SystemExit(f"cannot reach {url}: {e.reason}")

    def login(self, user, password):
        self.token = self.call("POST", "/auth/login",
                               {"username": user, "password": password})["token"]


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://localhost:8080")
    ap.add_argument("--user", default="admin")
    ap.add_argument("--password", required=True)
    ap.add_argument("--days", type=int, default=60, help="how many days back to fill")
    ap.add_argument("--seed", type=int, default=7)
    ap.add_argument("--overwrite", action="store_true",
                    help="also re-log entries that already have a status")
    args = ap.parse_args()

    random.seed(args.seed)
    c = Client(args.base)
    c.login(args.user, args.password)
    print(f"signed in to {args.base} as {args.user}")

    cats = {x["name"]: x["id"] for x in c.call("GET", "/categories")}
    for name in {b[4] for b in BLOCKS}:
        if name not in cats:
            cats[name] = c.call("POST", "/categories", {"name": name, "color": "#6366f1"})["id"]

    templates = c.call("GET", "/templates")
    tpl = next((t for t in templates if t["name"] == TEMPLATE_NAME), None)
    if tpl is None:
        tpl = c.call("POST", "/templates", {"name": TEMPLATE_NAME, "activate": True})
        for title, start, end, days, cat, tags, required, _ in BLOCKS:
            c.call("POST", f"/templates/{tpl['id']}/blocks", {
                "title": title, "start_time": start, "end_time": end, "days": days,
                "category_id": cats[cat], "tags": tags, "is_required": required,
            })
        print(f"created template “{TEMPLATE_NAME}” with {len(BLOCKS)} blocks")
    else:
        c.call("POST", f"/templates/{tpl['id']}/activate")
        print(f"reusing template “{TEMPLATE_NAME}”")

    reliability = {b[0]: b[7] for b in BLOCKS}
    today = dt.date.fromisoformat(c.call("GET", "/auth/me")["today"])
    logged = 0

    for offset in range(args.days, -1, -1):
        day = today - dt.timedelta(days=offset)
        iso = day.isoformat()
        payload = c.call("POST", f"/days/{iso}/regenerate")

        # A slow drift upward over the window, plus per-day noise: some days
        # simply go badly, and that is what makes the streak chart interesting.
        trend = 0.72 + 0.22 * (1 - offset / max(args.days, 1))
        day_factor = random.gauss(trend, 0.16)
        if random.random() < 0.07:
            day_factor *= 0.35  # an occasional write-off day

        for e in payload["entries"]:
            if e["status"] != "pending" and not args.overwrite:
                continue
            if offset == 0 and int(e["start_time"][:2]) > dt.datetime.now().hour:
                continue  # leave the rest of today open

            p = max(0.02, min(0.98, reliability.get(e["title"], 0.7) * day_factor))
            roll = random.random()
            if roll < p:
                status = "done"
                actual = int(e["planned_minutes"] * random.uniform(0.85, 1.15))
            elif roll < p + 0.13:
                status = "partial"
                actual = int(e["planned_minutes"] * random.uniform(0.3, 0.6))
            elif roll < p + 0.20:
                status = "skipped"
                actual = None
            else:
                status = "missed"
                actual = None

            patch = {"status": status}
            if actual is not None:
                patch["actual_minutes"] = actual
                patch["mood"] = max(1, min(5, round(random.gauss(3.6 if status == "done" else 2.8, 0.8))))
                patch["energy"] = max(1, min(5, round(random.gauss(3.4, 0.9))))
            c.call("PATCH", f"/entries/{e['id']}", patch)
            logged += 1

        if offset % 10 == 0:
            c.call("PATCH", f"/days/{iso}", {
                "note": random.choice([
                    "Slept badly, everything ran late.",
                    "Good momentum — protected the morning block.",
                    "Meetings ate the afternoon.",
                    "Quiet day, got through the backlog.",
                ]),
                "mood": max(1, min(5, round(random.gauss(3.5, 0.9)))),
                "energy": max(1, min(5, round(random.gauss(3.3, 0.9)))),
            })
        print(f"  {iso}: {len(payload['entries'])} entries", end="\r", flush=True)

    print(f"\ndone — logged {logged} entries across {args.days + 1} days")
    return 0


if __name__ == "__main__":
    sys.exit(main())
