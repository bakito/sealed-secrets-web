#!/bin/bash
# arg 1 mode: header | token
# Expects the chart to be installed with loadSecretsAllowedGroups=admins (see e2e.yaml).
set -e

MODE="${1:?mode header|token}"
URL="${BASE_URL:-http://localhost}/api"

b64url() { openssl base64 -A | tr '+/' '-_' | tr -d '='; }
jwt() { echo "$(echo -n '{"alg":"none"}' | b64url).$(echo -n "$1" | b64url).sig"; }

# prints "<status>" for GET $URL/<path> with the extra curl args
status() { curl -s -o /dev/null -w '%{http_code}' --noproxy '*' "${URL}/${@}"; }

fail=0
expect() { # expected actual description
  if [ "$1" != "$2" ]; then echo "FAIL: $3 (expected $1, got $2)"; fail=1; else echo "OK: $3"; fi
}

case "${MODE}" in
  header) H=X-Forwarded-Groups
          allowed=("${H}: dev, admins") denied=("${H}: dev") ;;
  token)  H=Authorization
          allowed=("${H}: Bearer $(jwt '{"groups":["dev","admins"]}')")
          denied=("${H}: Bearer $(jwt '{"groups":["dev"]}')" "${H}: Bearer garbage" "X-Forwarded-Groups: admins") ;;
  *) echo "unknown mode ${MODE}"; exit 2 ;;
esac

echo "Test load-secrets group gating (${MODE} mode)"

expect 403 "$(status secrets)" "/secrets without credentials is denied"
expect 403 "$(status secret/default/x)" "/secret/:ns/:name without credentials is denied"
for h in "${denied[@]}"; do
  expect 403 "$(status secrets -H "${h}")" "/secrets denied for '${h:0:40}'"
done
# allowed callers pass the gate; the result itself depends on the cluster, so only "not 403"
code="$(status secrets -H "${allowed[0]}")"
[ "${code}" != "403" ] && echo "OK: /secrets allowed for member (${code})" || { echo "FAIL: /secrets denied for member"; fail=1; }

expect '{"loadSecrets":false}' "$(curl -s --noproxy '*' ${URL}/capabilities)" "capabilities false without credentials"
expect '{"loadSecrets":true}' "$(curl -s --noproxy '*' -H "${allowed[0]}" ${URL}/capabilities)" "capabilities true for member"

# other endpoints stay open
expect 200 "$(status certificate)" "/certificate is not gated"

exit ${fail}
