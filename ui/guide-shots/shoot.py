"""Screenshots for the guide (ui/public/guide/img), from a dev UI proxied
to a live hub. Read only: every non-GET request is answered in the browser;
the deploy and the build run are faked (a made-up revision, a canned log).

  FLEET_API=http://<hub>:8088 npx vite --port 5188     # in ui/, from nix develop
  FLEET_HUB=http://<hub>:8088 GUIDE_HOST=fortress GUIDE_DIFF=187:188 \
    python3 ui/guide-shots/shoot.py /tmp/shots         # light and dark PNGs
  for f in /tmp/shots/*.png; do cwebp -q 82 "$f" -o ui/public/guide/img/$(basename "${f%.png}").webp; done

Python needs playwright (python3.withPackages (p: [p.playwright])) and
PLAYWRIGHT_BROWSERS_PATH pointing at nixpkgs' playwright-driver.browsers.
GUIDE_HOST should have actions, rollback, deploys, watched units and blocky;
GUIDE_DIFF is a pair of its generations with a readable diff (a nixpkgs bump).
The marker positions are tuned to the current layout: check every shot."""
import json, os, sys, time, urllib.request
from playwright.sync_api import sync_playwright

UI = "http://localhost:5188/"
HUB = os.environ["FLEET_HUB"]
HOST = os.environ.get("GUIDE_HOST", "fortress")
DIFF_FROM, DIFF_TO = os.environ.get("GUIDE_DIFF", "187:188").split(":")
OUT = sys.argv[1]
REV = "3c9e1f27b54d0a8e6f1c2b9d7a4e5f60819c3d2a"

def fetch(path):
    return json.load(urllib.request.urlopen(HUB + path))
real_builds = fetch(f"/api/hosts/{HOST}/api/builds")
fake_diff = fetch(f"/api/hosts/{HOST}/api/diff?from={DIFF_FROM}&to={DIFF_TO}")
fake_build = dict(real_builds[0], rev=REV, revCount=347, built=int(time.time()) - 240,
    lastModified=int(time.time()) - 900, configRev=REV, configCommitted=int(time.time()) - 900,
    path=f"/nix/store/0000000000000000000000000000000-nixos-system-{HOST}-27.05.20261222.5d1e0a7",
    nixosVersion="27.05.20261222.5d1e0a7", nixpkgsRev="5d1e0a7",
    activation={"units": {"restart": ["blocky.service", "dnscrypt-proxy.service", "sshd.service"],
                           "reload": ["dbus-broker.service"], "start": ["fleet-agent.service"], "stop": ["fleet-agent.service"]},
                "text": "would restart the following units: blocky.service, dnscrypt-proxy.service, sshd.service\n"})

state = {"t0": None}

import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
class SSE(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        self.send_response(200); self.send_header("content-type", "text/event-stream"); self.send_header("cache-control", "no-cache"); self.end_headers()
        t0 = state["t0"] or int(time.time()); sent = 0
        try:
            for _ in range(600):
                n = state.get("loglines", len(LOG))
                while sent < n:
                    self.wfile.write(("data: " + json.dumps({"__CURSOR": f"c{sent}", "__REALTIME_TIMESTAMP": str((t0 + sent * 17) * 1_000_000),
                        "MESSAGE": LOG[sent], "PRIORITY": "6"}) + "\n\n").encode()); sent += 1
                self.wfile.flush(); time.sleep(0.1)
        except (BrokenPipeError, ConnectionResetError):
            pass
sse = ThreadingHTTPServer(("127.0.0.1", 5199), SSE)
threading.Thread(target=sse.serve_forever, daemon=True).start()
LOG = [
    "Starting Fleet: build nixos-config at head…",
    "fetching git+ssh://git@github.com/kmboyle/nixos-config?ref=refs/heads/master",
    "head is " + REV[:12],
    f"building '/nix/store/…-nixos-system-{HOST}-27.05.20261222.5d1e0a7.drv'…",
    "copying path '/nix/store/…-linux-6.18.69' from 'https://cache.nixos.org'…",
    "copying path '/nix/store/…-blocky-0.27.1' from 'https://cache.nixos.org'…",
    "building '/nix/store/…-etc.drv'…",
    f"building '/nix/store/…-nixos-system-{HOST}-27.05.20261222.5d1e0a7.drv'…",
    "dry-activate: would restart blocky.service, dnscrypt-proxy.service, sshd.service",
    "built " + REV[:7] + " in /var/lib/fleet-deploy",
]

def route(r):
    req = r.request; u = req.url
    if req.method != "GET":
        if "/api/build/" in u or "/api/deploy/" in u or "/api/actions/" in u:
            state["t0"] = int(time.time())
            unit = "fleet-build@head.service" if "/build/" in u else "fleet-deploy@x.service"
            return r.fulfill(json={"unit": unit, "started": state["t0"], "boot": "b"})
        return r.fulfill(status=418, body="blocked")
    if u.endswith(f"/hosts/{HOST}/api/builds"):
        builds = [fake_build] + real_builds if state.get("built", True) else real_builds
        return r.fulfill(json=builds)
    if "build%3A" in u or "build:" in u:
        return r.fulfill(json=fake_diff)
    if "/api/unit?unit=fleet-build" in u:
        t0 = state["t0"] or int(time.time())
        done = time.time() - t0 > state.get("runfor", 9999)
        return r.fulfill(json={"activeState": "inactive" if done else "activating",
                               "result": "success", "changed": t0 + 163 if done else t0, "boot": "b"})
    if "/api/log?unit=fleet-build" in u:
        return r.continue_(url="http://127.0.0.1:5199/log")
    r.continue_()

MARK_JS = """([x, y, n]) => {
  const d = document.createElement('div'); d.className = 'guide-mark'; d.textContent = n
  Object.assign(d.style, {position: 'absolute', left: (x - 11) + 'px', top: (y - 11) + 'px', width: '22px', height: '22px',
    borderRadius: '50%', background: '#e8590c', color: '#fff', font: '700 12px/22px system-ui, sans-serif',
    textAlign: 'center', zIndex: 2147483647, boxShadow: '0 0 0 2px #fff, 0 1px 4px rgb(0 0 0 / .4)', pointerEvents: 'none'})
  ;(document.querySelector('dialog[open]') ?? document.body).appendChild(d)
}"""
MARK_DIALOG_JS = MARK_JS.replace("position: 'absolute'", "position: 'fixed'")

def mark(pg, loc, n, side="left", dx=0, dy=0, fixed=False):
    b = loc.bounding_box()
    sx, sy = (0, 0) if fixed else pg.evaluate("[scrollX, scrollY]")
    x = {"left": b["x"] - 14, "right": b["x"] + b["width"] + 14, "top": b["x"] + 10}[side] + sx + dx
    y = (b["y"] - 12 if side == "top" else b["y"] + min(b["height"], 26) / 2) + sy + dy
    if fixed:  # inside a modal dialog: page coordinates, fixed
        pg.evaluate(MARK_DIALOG_JS, [x, y, n])
    else:
        pg.evaluate(MARK_JS, [x, y, n])

def unmark(pg):
    pg.evaluate("document.querySelectorAll('.guide-mark').forEach(e => e.remove())")

def region(pg, top_loc, bottom_loc=None, pad=16, height=None):
    a = top_loc.bounding_box(); sy = 0
    y0 = a["y"] + sy - pad
    y1 = (bottom_loc.bounding_box()["y"] + bottom_loc.bounding_box()["height"] + pad) if bottom_loc else y0 + height
    return {"x": 0, "y": max(0, y0), "width": pg.viewport_size["width"], "height": y1 - max(0, y0)}

def shoot(scheme):
    S = lambda name: f"{OUT}/{name}-{scheme}.png"
    with sync_playwright() as p:
        b = p.chromium.launch()
        ctx = b.new_context(viewport={"width": 1240, "height": 860}, color_scheme=scheme, device_scale_factor=2)
        ctx.route("**/api/**", route)
        pg = ctx.new_page()

        # 1. Overview
        state["built"] = False
        pg.goto(UI); pg.wait_for_selector(".host .actions button"); pg.wait_for_timeout(2500)
        card = pg.locator("li.host").filter(has_text=HOST)
        mark(pg, pg.locator(".top .facts"), 1, "left", dx=-4)
        mark(pg, pg.get_by_role("button", name="build latest everywhere"), 2, "right")
        mark(pg, card.locator(".name"), 3, "right")
        mark(pg, card.locator(".facts.small"), 4, "left", dx=-6)
        mark(pg, card.locator(".badges"), 5, "left", dx=-6)
        mark(pg, card.locator(".badge.bad"), 6, "right")
        mark(pg, card.locator("p.upgrade").first, 7, "left", dx=-6)
        mark(pg, card.locator("p.upgrade").nth(1), 8, "left", dx=-6)
        mark(pg, card.locator(".actions"), 9, "left", dx=-6)
        pg.screenshot(path=S("overview"), clip=region(pg, pg.locator("h1"), pg.locator("ul.hosts"), pad=24))
        unmark(pg)
        act = pg.locator("section.activity")
        pg.screenshot(path=S("activity"), clip=region(pg, act, None, pad=12, height=300))

        # 2. Host page header, with a (made-up) build waiting to deploy
        state["built"] = True
        pg.goto(UI + "#/hosts/" + HOST); pg.wait_for_selector(".callout.deploy"); pg.wait_for_timeout(3000)
        mark(pg, pg.locator("header.host .facts b.dirty").last, 1, "top", dx=60)
        mark(pg, pg.locator("ul.services li").last, 2, "right")
        mark(pg, pg.locator(".blocky button"), 3, "right")
        mark(pg, pg.locator("header.host .actions button").last, 4, "right")
        mark(pg, pg.locator(".callout.deploy"), 5, "left")
        mark(pg, pg.locator("p.callout"), 6, "right")
        mark(pg, pg.get_by_role("tablist", name="Details"), 7, "right")
        pg.screenshot(path=S("host"), clip=region(pg, pg.locator(".topline"), pg.get_by_role("tablist", name="Details"), pad=20))
        unmark(pg)

        # 3. Timeline, hovering an older generation
        items = pg.locator("ol.timeline > li")
        items.nth(2).hover(); pg.wait_for_timeout(300)
        mark(pg, items.nth(0).locator(".badge.current"), 1, "top", dy=0)
        mark(pg, items.nth(1).locator(".tally"), 2, "left", dx=0, dy=0)
        mark(pg, items.nth(1).locator(".size"), 3, "right", dx=-4)
        mark(pg, items.nth(2).locator("button.switch"), 4, "right")
        pg.screenshot(path=S("timeline"), clip={**region(pg, pg.locator("h2.section").first, items.nth(4), pad=14), "width": 520})
        unmark(pg)

        # 4. A diff between two generations
        e188 = pg.locator("ol.timeline > li").filter(has_text=f"#{DIFF_TO}").locator("button.entry")
        e188.scroll_into_view_if_needed(); e188.click()
        pg.wait_for_selector(f"section.diff h2:has-text('#{DIFF_FROM}')"); pg.wait_for_timeout(500)
        diff = pg.locator("section.diff")
        to_top(pg, diff)
        mark(pg, diff.locator(".stats > span").first, 1, "left", dx=-4)
        mark(pg, diff.locator(".stats span[title]"), 2, "top", dx=10)
        mark(pg, diff.locator(".controls .tabs"), 3, "right")
        mark(pg, diff.locator("input[type=search]"), 4, "left")
        mark(pg, diff.locator("tbody tr").first.locator(".vers"), 5, "left", dx=-2)
        mark(pg, diff.locator("tbody tr").first.locator(".bar"), 6, "left")
        bb = diff.bounding_box(); sy = 0
        pg.screenshot(path=S("diff"), clip={"x": bb["x"] - 24, "y": bb["y"] + sy - 24, "width": bb["width"] + 48, "height": 520})
        unmark(pg)

        # 5. Flake inputs
        pg.get_by_role("tab", name="Flake inputs").click(); pg.wait_for_timeout(400)
        inp = pg.locator("section.inputs")
        to_top(pg, inp)
        mark(pg, inp.locator(".match"), 1, "right")
        mark(pg, inp.locator(".meter").first, 2, "top")
        mark(pg, inp.locator(".days").first, 3, "top", dx=-10)
        bb = inp.bounding_box(); sy = 0
        pg.screenshot(path=S("inputs"), clip={"x": bb["x"] - 24, "y": bb["y"] + sy - 24, "width": bb["width"] + 48, "height": min(bb["height"], 560) + 48})
        unmark(pg)

        # 6. CVEs, the worst group open
        pg.get_by_role("tab", name="CVEs").click(); pg.wait_for_timeout(400)
        cv = pg.locator("section.cves")
        cv.locator("button.group").nth(1).click(); pg.wait_for_timeout(300)
        to_top(pg, cv)
        mark(pg, cv.locator("header .small"), 1, "right")
        mark(pg, cv.locator(".counts"), 2, "left", dx=-4)
        mark(pg, cv.locator("button.group").first, 3, "left", dx=-4)
        mark(pg, cv.locator(".fixable").first, 4, "right")
        mark(pg, cv.locator(".findings .row").first, 5, "left", dx=-4)
        bb = cv.bounding_box(); sy = 0
        pg.screenshot(path=S("cves"), clip={"x": bb["x"] - 24, "y": bb["y"] + sy - 24, "width": bb["width"] + 48, "height": 640})
        unmark(pg)

        # 7. Rollback: switch to an older generation (confirmation only)
        pg.get_by_role("tab", name="Changes").click()
        li = pg.locator("ol.timeline > li").nth(1)
        li.scroll_into_view_if_needed(); li.hover(); li.locator("button.switch").click()
        dlg = pg.locator("dialog[open]"); dlg.locator(".diff .tally").wait_for(); pg.wait_for_timeout(400)
        pg.screenshot(path=S("rollback"), clip=pad_box(dlg.bounding_box()))
        pg.keyboard.press("Escape"); pg.wait_for_timeout(300)

        # 8. Deploy review (the made-up build)
        pg.evaluate("scrollTo(0, 0)")
        pg.locator(".callout.deploy button").click()
        dlg = pg.locator("dialog[open]"); dlg.locator(".units").wait_for(); dlg.locator(".diff .tally").wait_for(); pg.wait_for_timeout(400)
        dlg.locator("input").fill("fortr")
        mark(pg, dlg.locator(".diff").first, 1, "left", fixed=True, dx=-4)
        mark(pg, dlg.locator(".units"), 2, "left", fixed=True, dx=-4)
        mark(pg, dlg.locator("label"), 3, "left", fixed=True, dx=-4)
        pg.screenshot(path=S("deploy"), clip=pad_box(dlg.bounding_box()))
        unmark(pg)
        pg.keyboard.press("Escape"); pg.wait_for_timeout(300)

        # 9. A run: build latest, log streaming, then done
        state.update(t0=None, runfor=9999, loglines=6)
        pg.get_by_role("button", name="build latest").click()
        dlg = pg.locator("dialog[open]")
        pg.screenshot(path=S("build-confirm"), clip=pad_box(dlg.bounding_box()))
        dlg.locator("button.go").click()
        dlg.locator(".log .line").nth(5).wait_for(); pg.wait_for_timeout(2500)
        mark(pg, dlg.locator("p.status"), 1, "left", fixed=True, dx=-4)
        mark(pg, dlg.locator(".log"), 2, "left", fixed=True, dx=-4, dy=10)
        pg.screenshot(path=S("run"), clip=pad_box(dlg.bounding_box()))
        unmark(pg)
        state.update(runfor=0, loglines=len(LOG))
        dlg.locator("p.status.done").wait_for(timeout=15000); pg.wait_for_timeout(1500)
        mark(pg, dlg.locator("p.status"), 1, "left", fixed=True, dx=-4)
        mark(pg, dlg.locator(".then button"), 2, "left", fixed=True)
        pg.screenshot(path=S("run-done"), clip=pad_box(dlg.bounding_box()))
        unmark(pg)
        pg.keyboard.press("Escape"); pg.wait_for_timeout(300)

        # 10. Ctrl+K
        pg.keyboard.press("Control+k")
        pal = pg.locator("dialog.palette[open]"); pal.wait_for(); pg.wait_for_timeout(300)
        pg.screenshot(path=S("palette"), clip=pad_box(pal.bounding_box()))
        pg.keyboard.press("Escape")
        b.close()

def to_top(pg, loc):
    loc.evaluate("e => { e.scrollIntoView({block: 'start'}); scrollBy(0, -40) }"); pg.wait_for_timeout(300)

def pad_box(bb, pad=28):
    return {"x": bb["x"] - pad, "y": bb["y"] - pad, "width": bb["width"] + 2 * pad, "height": bb["height"] + 2 * pad}

for scheme in sys.argv[2:] or ["light", "dark"]:
    shoot(scheme)
print("ok")
