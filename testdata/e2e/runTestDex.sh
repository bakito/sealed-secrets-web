#!/bin/bash
# Tests dex as OIDC provider of the kind cluster and of sealed-secrets-web (behind oauth2-proxy).
# Expects dex/setup.sh and the chart installed with dex/values.yaml (see e2e.yaml).
set -e
cd "$(dirname "${BASH_SOURCE[0]}")"
. dex/env.sh

ALICE="$(dex/token.sh alice)"
BOB="$(dex/token.sh bob)"

# prints "<status>" for GET ${PROXY_URL}/<path> with the extra curl args
status() { curl -s -o /dev/null -w '%{http_code}' --noproxy '*' "${PROXY_URL}/${@}"; }

fail=0
expect() { # expected actual description
  if [ "$1" != "$2" ]; then echo "FAIL: $3 (expected $1, got $2)"; fail=1; else echo "OK: $3"; fi
}
expect_not() { # unexpected actual description
  if [ "$1" == "$2" ]; then echo "FAIL: $3 (got $2)"; fail=1; else echo "OK: $3 ($2)"; fi
}

echo "Test dex as authentication provider of the cluster"
expect "oidc:alice@example.com" "$(dex/kubectl.sh alice auth whoami -o jsonpath='{.status.userInfo.username}')" "alice is authenticated by the kube-apiserver"
expect "oidc:bob@example.com" "$(dex/kubectl.sh bob auth whoami -o jsonpath='{.status.userInfo.username}')" "bob is authenticated by the kube-apiserver"
expect "oidc:admins" "$(dex/kubectl.sh alice auth whoami -o jsonpath='{.status.userInfo.groups[0]}')" "alice is in group admins"
expect "oidc:users" "$(dex/kubectl.sh bob auth whoami -o jsonpath='{.status.userInfo.groups[0]}')" "bob is in group users"
expect "yes" "$(dex/kubectl.sh alice auth can-i create secrets -n default || true)" "alice (admin) may create secrets"
expect "no" "$(dex/kubectl.sh bob auth can-i create secrets -n default || true)" "bob (user) may not create secrets"
expect "yes" "$(dex/kubectl.sh bob auth can-i list pods -n default || true)" "bob (user) may list pods"

echo "Test dex login for sealed-secrets-web (oauth2-proxy)"
expect 302 "$(status api/capabilities)" "without login the proxy redirects to dex"
# browser flow: redirect to the dex login form, log in as bob, return to the app with a session cookie
JAR="$(mktemp)"
browser() { curl -s --noproxy '*' -L -b "${JAR}" -c "${JAR}" --cacert "${DEX_CERTS}/ca.crt" "${@}"; }
LOGIN_URL="$(browser -o /dev/null -w '%{url_effective}' "${PROXY_URL}/api/capabilities")"
expect "${DEX_ISSUER}/auth/local/login" "${LOGIN_URL%%\?*}" "the redirect ends on the dex login page"
browser -o /dev/null --data-urlencode login=bob@example.com --data-urlencode password=password "${LOGIN_URL}"
expect '{"loadSecrets":true}' "$(browser "${PROXY_URL}/api/capabilities")" "bob can log in with the dex login form"
rm -f "${JAR}"
expect 401 "$(status api/capabilities -H "Authorization: Bearer garbage" -H "Accept: application/json")" "an invalid token is rejected by the proxy"
expect 200 "$(status _health -H "Authorization: Bearer ${BOB}")" "sealed-secrets-web is reachable with a dex token"

echo "Test load-secrets group gating with dex users"
expect '{"loadSecrets":true}' "$(curl -s --noproxy '*' -H "Authorization: Bearer ${ALICE}" "${PROXY_URL}/api/capabilities")" "capabilities true for alice"
expect '{"loadSecrets":true}' "$(curl -s --noproxy '*' -H "Authorization: Bearer ${BOB}" "${PROXY_URL}/api/capabilities")" "capabilities true for bob"
expect 200 "$(status api/secrets -H "Authorization: Bearer ${ALICE}")" "alice may list secrets"
expect_not 403 "$(status api/secret/kube-system/x -H "Authorization: Bearer ${ALICE}")" "alice may load from any namespace"
expect_not 403 "$(status api/secret/default/x -H "Authorization: Bearer ${BOB}")" "bob may load from namespace default"
expect 403 "$(status api/secret/kube-system/x -H "Authorization: Bearer ${BOB}")" "bob is denied in other namespaces"

exit ${fail}
