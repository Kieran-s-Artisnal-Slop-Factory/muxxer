#!/bin/bash
# End-to-end journey against a freshly-initialised muxxerr.
# MSYS_NO_PATHCONV stops Git Bash rewriting leading-slash values into
# Windows paths before curl ever sees them.
export MSYS_NO_PATHCONV=1
B=${B:-http://127.0.0.1:8099}
cd "$(dirname "$0")"
mkdir -p .work && cd .work
pass=0; fail=0
ok()  { pass=$((pass+1)); printf "  \033[32mPASS\033[0m %s\n" "$1"; }
no()  { fail=$((fail+1)); printf "  \033[31mFAIL\033[0m %s — %s\n" "$1" "$2"; }
is()  { if [ "$2" = "$3" ]; then ok "$1"; else no "$1" "got '$2' want '$3'"; fi; }
has() { if echo "$2" | grep -q "$3"; then ok "$1"; else no "$1" "missing '$3'"; fi; }
hasnt(){ if echo "$2" | grep -q "$3"; then no "$1" "unexpectedly contains '$3'"; else ok "$1"; fi; }

csrf() { grep mux_csrf "$1" | awk '{print $7}'; }
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
loc()  { curl -s -o /dev/null -w '%{redirect_url}' "$@"; }

signup() { # jar user pass -> echoes passphrase
  rm -f "$1"; curl -s -c "$1" $B/signup >/dev/null
  curl -s -c "$1" -b "$1" -X POST $B/signup \
    --data-urlencode "csrf_token=$(csrf $1)" --data-urlencode "username=$2" \
    --data-urlencode "password=$3" --data-urlencode "password_confirm=$3" -o ./su.html
  grep -oE '[a-z]+(-[a-z]+){5}' ./su.html | head -1
}
add() { curl -s -c "$1" -b "$1" -X POST "$B/apps/$2/install" \
    --data-urlencode "csrf_token=$(csrf $1)" -o /dev/null -w '%{http_code}'; }
row() { echo "{\"rows\":{\"links\":[{\"id\":\"$1\",\"url\":\"https://ex.com/$1\",\"title\":\"$2\",\"added_at\":\"2026-07-20T10:00:00Z\",\"updated_at\":\"2026-07-20T10:00:00Z\"}]}}"; }

echo "── identity ──────────────────────────────────────────────"
PP1=$(signup j1.txt kieran "correct-horse-battery")
has "first signup issues a 6-word passphrase" "$PP1" '^[a-z]*-[a-z]*-[a-z]*-[a-z]*-[a-z]*-[a-z]*$'
is  "first user became admin" "$(code -b j1.txt $B/admin)" "200"
PP2=$(signup j2.txt alex "another-long-password")
is  "second user is not admin" "$(code -b j2.txt $B/admin)" "403"
is  "short password rejected" "$(rm -f jz.txt; curl -s -c jz.txt $B/signup>/dev/null; curl -s -c jz.txt -b jz.txt -X POST $B/signup --data-urlencode "csrf_token=$(csrf jz.txt)" --data-urlencode 'username=bob' --data-urlencode 'password=short' --data-urlencode 'password_confirm=short' -o /dev/null -w '%{http_code}')" "400"
is  "reserved username rejected" "$(rm -f jz.txt; curl -s -c jz.txt $B/signup>/dev/null; curl -s -c jz.txt -b jz.txt -X POST $B/signup --data-urlencode "csrf_token=$(csrf jz.txt)" --data-urlencode 'username=admin' --data-urlencode 'password=a-long-enough-password' --data-urlencode 'password_confirm=a-long-enough-password' -o /dev/null -w '%{http_code}')" "400"
is  "bad CSRF refused" "$(code -b j1.txt -X POST $B/apps/readerr/install --data-urlencode 'csrf_token=nope')" "403"

echo "── provisioning and the app itself ───────────────────────"
is  "kieran adds readerr" "$(add j1.txt readerr)" "303"
is  "kieran adds workoutt" "$(add j1.txt workoutt)" "303"
is  "alex adds readerr" "$(add j2.txt readerr)" "303"
APP=$(curl -s -b j1.txt -H 'Sec-Fetch-Mode: navigate' $B/kieran/readerr/)
hasnt "sentinel base fully rewritten" "$APP" '__MUX__'
has "links carry the tenant prefix" "$APP" 'href="/kieran/readerr/'
has "owner guard injected" "$APP" '__mux_owner'
has "guard names the right owner" "$APP" 'OWNER="kieran",APP="readerr"'
is  "asset serves" "$(code -b j1.txt $B/kieran/readerr/_astro/Layout.C7_vgLkn.css)" "200"
is  "service worker serves" "$(code -b j1.txt $B/kieran/readerr/sw.js)" "200"
is  "manifest serves" "$(code -b j1.txt $B/kieran/readerr/manifest.webmanifest)" "200"
is  "inner page serves" "$(code -b j1.txt $B/kieran/readerr/settings/)" "200"
is  "workoutt serves too" "$(code -b j1.txt $B/kieran/workoutt/)" "200"
is  "bare app path redirects to slash" "$(code -b j1.txt $B/kieran/readerr)" "301"
is  "unknown app is 404" "$(code -b j1.txt $B/kieran/nosuchapp/)" "404"

echo "── sync, both the prefixed and the compatibility path ────"
has "prefixed push accepted" "$(curl -s -b j1.txt -X POST $B/kieran/readerr/sync/push -H 'Content-Type: application/json' -d "$(row k1 'kieran-prefixed')")" 'server_seq'
has "root push via Referer shim accepted" "$(curl -s -b j1.txt -X POST $B/sync/push -H 'Content-Type: application/json' -H "Referer: $B/kieran/readerr/settings/" -d "$(row k2 'kieran-shim')")" 'server_seq'
PULL=$(curl -s -b j1.txt "$B/kieran/readerr/sync/pull?since=0")
has "prefixed row present" "$PULL" 'kieran-prefixed'
has "shim row present (same instance)" "$PULL" 'kieran-shim'
is  "shim without a referer refuses" "$(code -b j1.txt -X POST $B/sync/push -H 'Content-Type: application/json' -d '{"rows":{}}')" "404"

echo "── tenant isolation ──────────────────────────────────────"
curl -s -b j2.txt -X POST $B/alex/readerr/sync/push -H 'Content-Type: application/json' -d "$(row a1 'ALEX-ONLY')" >/dev/null
APULL=$(curl -s -b j2.txt "$B/alex/readerr/sync/pull?since=0")
has  "alex sees his own row" "$APULL" 'ALEX-ONLY'
hasnt "alex cannot see kieran's data" "$APULL" 'kieran-'
is  "alex blocked from kieran's app" "$(code -b j2.txt $B/kieran/readerr/)" "403"
is  "alex blocked from kieran's API" "$(code -b j2.txt "$B/kieran/readerr/sync/pull?since=0")" "403"
is  "shim cannot cross tenants" "$(code -b j2.txt -H "Referer: $B/kieran/readerr/" "$B/sync/pull?since=0")" "403"

echo "── unauthenticated behaviour ─────────────────────────────"
is  "navigation is redirected to login" "$(code -H 'Sec-Fetch-Mode: navigate' $B/kieran/readerr/)" "303"
is  "fetch gets 401, not an HTML redirect" "$(code -H 'Sec-Fetch-Mode: cors' "$B/kieran/readerr/sync/pull?since=0")" "401"
has "401 body is JSON the client can read" "$(curl -s -H 'Sec-Fetch-Mode: cors' "$B/kieran/readerr/sync/pull?since=0")" '"error":"unauthenticated"'
has "login URL carries next" "$(curl -s -D - -o /dev/null -H 'Sec-Fetch-Mode: navigate' $B/kieran/readerr/settings/ | grep -i '^location')" 'next=%2Fkieran%2Freaderr%2Fsettings%2F'

echo "── deep-link login round trip ────────────────────────────"
relogin() { rm -f jr.txt; curl -s -c jr.txt $B/login >/dev/null
  curl -s -c jr.txt -b jr.txt -X POST $B/login --data-urlencode "csrf_token=$(csrf jr.txt)" \
    --data-urlencode "username=$1" --data-urlencode "password=$2" --data-urlencode "next=$3" \
    -o /dev/null -w '%{redirect_url}'; }
is "gated at an app URL, login returns there" "$(relogin kieran correct-horse-battery /kieran/readerr/settings/)" "$B/kieran/readerr/settings/"
is "wrong user is not sent into that namespace" "$(relogin alex another-long-password /kieran/readerr/)" "$B/"
is "external next refused" "$(relogin kieran correct-horse-battery https://evil.example/)" "$B/"
is "protocol-relative next refused" "$(relogin kieran correct-horse-battery //evil.example/)" "$B/"
is "no next lands on the chooser" "$(relogin kieran correct-horse-battery '')" "$B/"

echo "── SSRF guard on readerr's /title ────────────────────────"
for u in "http://169.254.169.254/" "http://192.168.1.1/" "http://10.0.0.5/" "http://127.0.0.1:8099/admin" "http://localhost/" "file:///etc/passwd" "http://100.64.0.1/"; do
  enc=$(python -c "import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=''))" "$u")
  is "blocked $u" "$(code -b j1.txt "$B/kieran/readerr/title?url=$enc")" "403"
done
is "blocked through the shim too" "$(code -b j1.txt -H "Referer: $B/kieran/readerr/" "$B/title?url=http%3A%2F%2F169.254.169.254%2F")" "403"

echo "── export ────────────────────────────────────────────────"
curl -s -b j1.txt "$B/admin/instances/alex/readerr/export" -o ex.db -w ''
is "admin export is a real sqlite file" "$(head -c 15 ex.db)" "SQLite format 3"
is "admin export holds only alex's data" "$(python -c "
import sqlite3;c=sqlite3.connect('ex.db');print(','.join(r[0] for r in c.execute('select title from links')))")" "ALEX-ONLY"
is "self-export works" "$(code -b j2.txt $B/apps/readerr/export)" "200"
is "non-admin cannot export another user" "$(code -b j2.txt $B/admin/instances/kieran/readerr/export)" "403"

echo "── a static app: no process, no database, no dead links ──"
# The frontend-only kind. Everything asserted here is the ABSENCE of the sync
# machinery, which is the part that rots silently because nothing else looks at
# it. A static app that starts offering a database download is the regression.
is "kieran adds a static app" "$(add j1.txt local-sync-template)" "303"
SAPP=$(curl -s -b j1.txt -H 'Sec-Fetch-Mode: navigate' $B/kieran/local-sync-template/)
hasnt "sentinel rewritten in the static app too" "$SAPP" '__MUX__'
has "static app carries the tenant prefix" "$SAPP" '/kieran/local-sync-template/'
is "inner route serves" "$(code -b j1.txt $B/kieran/local-sync-template/editor/)" "200"
is "no database to download" "$(code -b j1.txt $B/apps/local-sync-template/export)" "404"
is "admin export refuses it as well" "$(code -b j1.txt $B/admin/instances/kieran/local-sync-template/export)" "404"
is "no logs either" "$(code -b j1.txt $B/apps/local-sync-template/logs)" "404"
SDASH=$(curl -s -b j1.txt $B/)
hasnt "dashboard offers no download link for it" "$SDASH" '/apps/local-sync-template/export'
has "dashboard says it has no database" "$SDASH" 'no database'

echo "── PWA assets are readable without a session ─────────────"
# A browser fetches <link rel="manifest"> with credentials OMITTED, so these
# must answer anonymously or every app is permanently un-installable.
for f in manifest.webmanifest icon.svg favicon.ico icon-maskable.svg; do
  is "anonymous $f" "$(code $B/kieran/readerr/$f)" "200"
done
# Only the files the app actually ships. A name on the allowlist that this app
# does not build (readerr has icon.svg, not favicon.svg) must fall through to
# the normal auth path rather than become a hole — ServePublicAsset returns
# false when the file is not there.
is "an allowlisted name the app does not ship is not public" "$(code $B/kieran/readerr/favicon.svg)" "401"
is "manifest declares the right type" "$(curl -s -o /dev/null -w '%{content_type}' $B/kieran/readerr/manifest.webmanifest)" "application/manifest+json"
is "the app shell is still behind auth" "$(code -H 'Sec-Fetch-Mode: navigate' $B/kieran/readerr/)" "303"
is "the API is still behind auth" "$(code -H 'Sec-Fetch-Mode: cors' "$B/kieran/readerr/sync/pull?since=0")" "401"
# net/http normalises the path and redirects; what matters is where you end
# up, which must not be a file outside the app's dist directory.
is "no traversal through the public path" "$(curl -s -L -o /dev/null -w '%{http_code}' --path-as-is "$B/kieran/readerr/../../../go.mod")" "404"

echo "── dashboard metadata ────────────────────────────────────"
DASH=$(curl -s -b j1.txt $B/)
has "app icon rendered" "$DASH" 'app-card__icon'
has "added date rendered" "$DASH" '<dt>Added</dt>'
has "database size rendered" "$DASH" '<dt>Database</dt>'
has "logs link rendered" "$DASH" '/apps/readerr/logs'

echo "── version and release notes ─────────────────────────────"
# The footer's version is a control, not decoration: it opens muxxerr's own
# release notes. Both halves are asserted because either can rot on its own —
# muxbuild not writing runtime/changelog.html leaves a version with no modal,
# and a template change can leave a modal nothing opens.
FOOT=$(curl -s -b j1.txt $B/)
has "footer carries the gateway version" "$FOOT" 'class="footer-version"'
has "and it opens the gateway's release notes" "$FOOT" 'data-open-dialog="notes-mux"'
has "the gateway's own modal is rendered" "$FOOT" 'id="notes-mux"'
has "an app's release notes say when it was built" "$FOOT" 'Built [A-Z][a-z]* [0-9]*[a-z][a-z],'
has "and link the commit to its repository" "$FOOT" 'class="build-chip" href="https://github.com/'
has "commit links leave safely" "$FOOT" 'rel="noopener noreferrer"'
hasnt "the old footer tagline is gone" "$FOOT" 'one process and one database per person'
# The version is public: it shows on the login page, where there is no session.
has "version shows to a signed-out visitor" "$(curl -s $B/login)" 'class="footer-version"'

echo "── log viewer ────────────────────────────────────────────"
is "owner can read their own logs" "$(code -b j1.txt $B/apps/readerr/logs)" "200"
has "log lines rendered" "$(curl -s -b j1.txt $B/apps/readerr/logs)" 'class="logline'
has "structured level extracted" "$(curl -s -b j1.txt $B/apps/readerr/logs)" 'logline__level'
is "an unknown app has no log page" "$(code -b j1.txt $B/apps/nosuchapp/logs)" "404"
is "another user cannot read them" "$(code -b j2.txt $B/admin/instances/kieran/readerr/logs)" "403"
is "an admin can" "$(code -b j1.txt $B/admin/instances/alex/readerr/logs)" "200"
is "logs need a session" "$(code $B/apps/readerr/logs)" "303"

echo "── static assets are content-addressed ───────────────────"
VER=$(curl -s $B/login | grep -oE '/_mux/static/[a-f0-9]+/mux.css' | head -1)
has "stylesheet URL carries a version" "$VER" '/_mux/static/[a-f0-9]'
has "versioned assets are immutable" "$(curl -s -D - -o /dev/null $B$VER | grep -i cache-control)" 'immutable'

echo "── about modals (the app's README) ───────────────────────"
# Same modal as the release notes, different document, its own id — an app with
# both must not open one when the other is asked for.
has "installed card offers About" "$DASH" 'data-open-dialog="about-readerr"'
has "and renders the README modal" "$DASH" 'id="about-readerr"'
has "the About modal is titled as such" "$DASH" 'Readerr &mdash; about'
has "release notes keep their own id" "$DASH" 'data-open-dialog="notes-readerr"'
AVAIL=$(curl -s -b j2.txt $B/)
has "an app not yet added offers About too" "$AVAIL" 'data-open-dialog="about-workoutt"'

echo "── the add-app tool, inside the gateway ──────────────────"
is  "admin can open it" "$(code -b j1.txt $B/tools/addapp/)" "200"
has "it is the muxaddapp form" "$(curl -s -b j1.txt $B/tools/addapp/)" 'id="tab-result"'
has "with a way back" "$(curl -s -b j1.txt $B/tools/addapp/)" 'Back to Muxxerr'
is  "bare path redirects to the slash form" "$(code -b j1.txt $B/tools/addapp)" "301"
is  "a user cannot" "$(code -b j2.txt $B/tools/addapp/)" "403"
is  "nor anonymously" "$(code $B/tools/addapp/)" "303"
has "the render endpoint answers an admin" "$(curl -s -b j1.txt -X POST $B/tools/addapp/api/render -H 'Content-Type: application/json' -d '{"name":"notes","kind":"static","source_kind":"submodule","repo_url":"https://example.com/n.git","frontend_dir":"."}')" '"name\\": \\"notes\\"'
is  "and refuses a user with JSON, not a redirect" "$(code -b j2.txt -X POST $B/tools/addapp/api/render -H 'Content-Type: application/json' -d '{}')" "403"
has "the tools menu offers it to the admin" "$DASH" 'href="/tools/addapp/"'
hasnt "but not to a user" "$AVAIL" 'href="/tools/addapp/"'

echo "── scheduled backups ─────────────────────────────────────"
is  "admin creates a schedule" "$(curl -s -c j1.txt -b j1.txt -X POST $B/admin/backups --data-urlencode "csrf_token=$(csrf j1.txt)" --data-urlencode 'label=Daily' --data-urlencode 'every=1d' --data-urlencode 'keep=2' -o /dev/null -w '%{http_code}')" "303"
is  "a bad frequency is sent back to the card" "$(loc -c j1.txt -b j1.txt -X POST $B/admin/backups --data-urlencode "csrf_token=$(csrf j1.txt)" --data-urlencode 'label=Bad' --data-urlencode 'every=sometimes' --data-urlencode 'keep=2')" "$B/admin#backups"
ADM=$(curl -s -b j1.txt $B/admin)
has "the schedule is listed" "$ADM" 'every day'
has "with a run-now control" "$ADM" 'action="/admin/backups/1/run"'
hasnt "the rejected one is not" "$ADM" '>Bad<'
is  "run now" "$(curl -s -c j1.txt -b j1.txt -X POST $B/admin/backups/1/run --data-urlencode "csrf_token=$(csrf j1.txt)" -o /dev/null -w '%{http_code}')" "303"
LIST=$(curl -s -b j1.txt $B/admin/backups)
has "the listing shows kieran's readerr snapshot" "$LIST" 'href="/admin/backups/1/kieran/readerr/'
has "and alex's" "$LIST" 'href="/admin/backups/1/alex/readerr/'
SNAP=$(echo "$LIST" | grep -oE '/admin/backups/1/alex/readerr/[0-9TZ-]+\.db' | head -1)
curl -s -b j1.txt "$B$SNAP" -o snap.db
is  "a snapshot downloads as a real sqlite file" "$(head -c 15 snap.db)" "SQLite format 3"
is  "a user cannot see the backups" "$(code -b j2.txt $B/admin/backups)" "403"
is  "nor download one" "$(code -b j2.txt $B$SNAP)" "403"
is  "a file that is not a snapshot is not served" "$(code -b j1.txt $B/admin/backups/1/alex/readerr/readerr.db)" "404"
is  "removing the schedule" "$(curl -s -c j1.txt -b j1.txt -X POST $B/admin/backups/1/delete --data-urlencode "csrf_token=$(csrf j1.txt)" -o /dev/null -w '%{http_code}')" "303"
hasnt "forgets the rule" "$(curl -s -b j1.txt $B/admin)" 'action="/admin/backups/1/run"'

echo "── update check on the admin page ────────────────────────"
ADM=$(curl -s -b j1.txt $B/admin)
has "the apps card offers a check" "$ADM" 'action="/admin/apps/check"'
has "and says nothing has been checked yet" "$ADM" 'not checked yet'
is  "a user cannot run it" "$(code -b j2.txt -X POST $B/admin/apps/check --data-urlencode "csrf_token=$(csrf j2.txt)")" "403"
is  "the admin can" "$(curl -s -c j1.txt -b j1.txt -X POST $B/admin/apps/check --data-urlencode "csrf_token=$(csrf j1.txt)" -o /dev/null -w '%{http_code}')" "303"
ADM=$(curl -s -b j1.txt $B/admin)
has "every app then has a verdict" "$ADM" 'Last checked'
# Whether this box can reach GitHub is not the suite's business; what is, is
# that each row says one of the three things and never a blank.
is  "no row is left without a status" "$(echo "$ADM" | grep -c 'Up to date\|commits* behind\|Could not check')" "4"

echo
echo "══════════════════════════════════════════════════════════"
printf "  %d passed, %d failed\n" "$pass" "$fail"
[ "$fail" -eq 0 ]
