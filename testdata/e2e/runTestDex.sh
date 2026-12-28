#!/bin/bash
# Tests dex as OIDC provider of the kind cluster and of sealed-secrets-web (behind oauth2-proxy).
# Expects dex/setup.sh and the chart installed with the values of the mode (see e2e.yaml):
#   runTestDex.sh [groups]    dex/values.yaml: loading is restricted with loadSecretsAllowedGroups
#   runTestDex.sh user-token  dex/values-user-token.yaml: secrets are loaded with the token of the user (cluster RBAC)
set -e
MODE="${1:-groups}"
case "${MODE}" in groups | user-token) ;; *) echo "unknown mode ${MODE}"; exit 1 ;; esac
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

echo "Test dex as authentication provider of the cluster"
expect "oidc:alice@example.com" "$(dex/kubectl.sh alice auth whoami -o jsonpath='{.status.userInfo.username}')" "alice is authenticated by the kube-apiserver"
expect "oidc:bob@example.com" "$(dex/kubectl.sh bob auth whoami -o jsonpath='{.status.userInfo.username}')" "bob is authenticated by the kube-apiserver"
expect "oidc:admins" "$(dex/kubectl.sh alice auth whoami -o jsonpath='{.status.userInfo.groups[0]}')" "alice is in group admins"
expect "oidc:users" "$(dex/kubectl.sh bob auth whoami -o jsonpath='{.status.userInfo.groups[0]}')" "bob is in group users"
expect "yes" "$(dex/kubectl.sh alice auth can-i create secrets -n default || true)" "alice (admin) may create secrets"
expect "no" "$(dex/kubectl.sh bob auth can-i create secrets -n default || true)" "bob (user) may not create secrets in namespace default"
expect "no" "$(dex/kubectl.sh bob auth can-i get secrets -n default || true)" "bob (user) may not read secrets in namespace default"
expect "yes" "$(dex/kubectl.sh bob auth can-i create secrets -n bobs-domain || true)" "bob (user) may create secrets in namespace bobs-domain"
expect "yes" "$(dex/kubectl.sh bob auth can-i get secrets -n bobs-domain || true)" "bob (user) may read secrets in namespace bobs-domain"
expect "yes" "$(dex/kubectl.sh bob auth can-i create deployments -n bobs-domain || true)" "bob (user) may edit namespace bobs-domain"
expect "no" "$(dex/kubectl.sh bob auth can-i create deployments -n default || true)" "bob (user) may not edit namespace default"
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

echo "Test loading secrets with dex users (${MODE})"
expect '{"loadSecrets":true}' "$(curl -s --noproxy '*' -H "Authorization: Bearer ${ALICE}" "${PROXY_URL}/api/capabilities")" "capabilities true for alice"
expect '{"loadSecrets":true}' "$(curl -s --noproxy '*' -H "Authorization: Bearer ${BOB}" "${PROXY_URL}/api/capabilities")" "capabilities true for bob"
expect 200 "$(status api/secrets -H "Authorization: Bearer ${ALICE}")" "alice may list secrets"
expect 200 "$(status api/secrets -H "Authorization: Bearer ${BOB}")" "bob may list secrets"

echo "Test secrets of the dex users (RBAC of the cluster and loading by sealed-secrets-web)"
alice() { dex/kubectl.sh alice "${@}"; }
bob() { dex/kubectl.sh bob "${@}"; }
# prints the response of ${PROXY_URL}/<path> as json for the token (arg 1) with the extra curl args
api() { curl -s --noproxy '*' -H "Authorization: Bearer $1" -H "Accept: application/json" "${PROXY_URL}/${2}" "${@:3}"; }
# prints "ok" if the command succeeds, else "denied"
try() { if "${@}" >/dev/null 2>&1; then echo ok; else echo denied; fi; }
# prints the names "<namespace>/<name>" of the e2e secrets listed for the token
listed() { api "$1" api/secrets | jq -r '[.secrets[] | select(.name == "e2e-sealed") | "\(.namespace)/\(.name)"] | join(",")'; }
cleanup() {
  alice -n bobs-domain delete secret,sealedsecret e2e-shared e2e-sealed --ignore-not-found >/dev/null 2>&1 || true
  alice -n default delete secret,sealedsecret e2e-alice e2e-denied e2e-sealed --ignore-not-found >/dev/null 2>&1 || true
}
trap cleanup EXIT
cleanup

# e2e-shared (namespace bobs-domain) is accessible by alice and bob, e2e-alice (namespace default) only by alice
expect "ok" "$(try bob -n bobs-domain create secret generic e2e-shared --from-literal=owner=bob)" "bob creates the shared secret in namespace bobs-domain"
expect "bob" "$(bob -n bobs-domain get secret e2e-shared -o jsonpath='{.data.owner}' | base64 -d)" "bob reads the shared secret with kubectl"
expect "denied" "$(try bob -n default create secret generic e2e-denied --from-literal=owner=bob)" "bob can not create a secret in namespace default"
expect "ok" "$(try alice -n default create secret generic e2e-alice --from-literal=owner=alice)" "alice creates her secret in namespace default"
expect "denied" "$(try bob -n default get secret e2e-alice)" "bob can not read the secret of alice with kubectl"
expect "bob" "$(alice -n bobs-domain get secret e2e-shared -o jsonpath='{.data.owner}' | base64 -d)" "alice reads the shared secret with kubectl"

# loading the secrets with sealed-secrets-web follows the same namespaces
expect 200 "$(status api/secret/bobs-domain/e2e-shared -H "Authorization: Bearer ${BOB}")" "bob may load the shared secret"
expect "bob" "$(api "${BOB}" api/secret/bobs-domain/e2e-shared | jq -r '.data.owner' | base64 -d)" "bob gets the data of the shared secret"
expect 200 "$(status api/secret/bobs-domain/e2e-shared -H "Authorization: Bearer ${ALICE}")" "alice may load the shared secret"
expect "bob" "$(api "${ALICE}" api/secret/bobs-domain/e2e-shared | jq -r '.data.owner' | base64 -d)" "alice gets the data of the shared secret"
expect 200 "$(status api/secret/default/e2e-alice -H "Authorization: Bearer ${ALICE}")" "alice may load her secret"
expect "alice" "$(api "${ALICE}" api/secret/default/e2e-alice | jq -r '.data.owner' | base64 -d)" "alice gets the data of her secret"
expect 403 "$(status api/secret/default/e2e-alice -H "Authorization: Bearer ${BOB}")" "bob can not load the secret of alice"
DENIED="Loading secrets is not allowed"
if [ "${MODE}" = user-token ]; then
  # the message of the API server
  DENIED='secrets "e2e-alice" is forbidden: User "oidc:bob@example.com" cannot get resource "secrets" in API group "" in the namespace "default"'
fi
expect "${DENIED}" "$(api "${BOB}" api/secret/default/e2e-alice | jq -r '.error')" "bob gets no data of the secret of alice"
expect 403 "$(status api/secret/kube-system/e2e-alice -H "Authorization: Bearer ${BOB}")" "bob is denied in other namespaces"

# seal a secret for both namespaces; the list of sealed secrets is limited to the namespaces of the caller
for ns in bobs-domain default; do
  alice create secret generic e2e-sealed -n "${ns}" --from-literal=owner="${ns}" --dry-run=client -o json \
    | api "${BOB}" api/kubeseal --data-binary @- >"${DEX_CERTS}/e2e-sealed-${ns}.json"
  expect "SealedSecret ${ns}/e2e-sealed" "$(jq -r '"\(.kind) \(.metadata.namespace)/\(.metadata.name)"' "${DEX_CERTS}/e2e-sealed-${ns}.json")" "bob seals a secret for namespace ${ns}"
  expect "ok" "$(try alice apply -f "${DEX_CERTS}/e2e-sealed-${ns}.json")" "alice applies the sealed secret in namespace ${ns}"
  rm -f "${DEX_CERTS}/e2e-sealed-${ns}.json"
done
expect "bobs-domain/e2e-sealed" "$(listed "${BOB}")" "bob only lists the sealed secrets of namespace bobs-domain"
expect "bobs-domain/e2e-sealed,default/e2e-sealed" "$(listed "${ALICE}")" "alice lists the sealed secrets of all namespaces"
# the controller unseals into a secret that bob may read and load
alice -n bobs-domain wait sealedsecret/e2e-sealed --for=condition=Synced --timeout=60s >/dev/null 2>&1 || true
expect "bobs-domain" "$(bob -n bobs-domain get secret e2e-sealed -o jsonpath='{.data.owner}' | base64 -d)" "bob reads the unsealed secret with kubectl"
expect "bobs-domain" "$(api "${BOB}" api/secret/bobs-domain/e2e-sealed | jq -r '.data.owner' | base64 -d)" "bob loads the unsealed secret"

if [ "${MODE}" = user-token ]; then
  echo "Test that the app itself has no access to secrets and does not trust the proxy blindly"
  SA="system:serviceaccount:sealed-secrets-web:sealed-secrets-web"
  for r in "get secrets" "list sealedsecrets.bitnami.com"; do
    expect "no" "$(alice auth can-i ${r} -A --as="${SA}" 2>/dev/null || true)" "the service account may not ${r}"
  done
  # directly to the app, without the proxy
  direct() { curl -s -o /dev/null -w '%{http_code}' --noproxy '*' "${BASE_URL}/${@}"; }
  FORGED="$(echo -n '{"alg":"none"}' | base64 -w0).$(echo -n '{"email":"alice@example.com","groups":["admins"]}' | base64 -w0).c2ln"
  for path in api/secrets api/secret/default/e2e-alice; do
    expect 403 "$(direct "${path}")" "no access to ${path} without a token"
    expect 401 "$(direct "${path}" -H "Authorization: Bearer ${FORGED}")" "a forged token is rejected for ${path}"
  done
  expect '{"loadSecrets":false}' "$(curl -s --noproxy '*' "${BASE_URL}/api/capabilities")" "capabilities false without a token"
fi

exit ${fail}
