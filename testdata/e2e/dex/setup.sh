#!/bin/bash
# Creates a kind cluster that uses dex as OIDC authentication provider and installs dex and an oauth2-proxy
# for sealed-secrets-web. Used by the e2e workflow and by run-local.sh; safe to run again.
set -eo pipefail
. "$(dirname "${BASH_SOURCE[0]}")/env.sh"

VARS='${DEX_HOST} ${DEX_PORT} ${DEX_ISSUER} ${DEX_CLIENT_ID} ${DEX_CLIENT_SECRET} ${DEX_CERTS} ${APP_PORT} ${PROXY_PORT} ${PROXY_URL}'
render() { envsubst "${VARS}" <"${DEX_DIR}/${1}"; }
k() { kubectl --context "${KUBE_CONTEXT}" "${@}"; }

# --- certificates: the kube-apiserver only accepts https issuers ---
if [ ! -f "${DEX_CERTS}/tls.crt" ]; then
  echo "🔏 Generate dex certificates"
  mkdir -p "${DEX_CERTS}"
  openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj "/CN=dex-e2e-ca" \
    -keyout "${DEX_CERTS}/ca.key" -out "${DEX_CERTS}/ca.crt" 2>/dev/null
  openssl req -newkey rsa:2048 -nodes -subj "/CN=${DEX_HOST}" \
    -keyout "${DEX_CERTS}/tls.key" -out "${DEX_CERTS}/tls.csr" 2>/dev/null
  openssl x509 -req -in "${DEX_CERTS}/tls.csr" -days 3650 \
    -CA "${DEX_CERTS}/ca.crt" -CAkey "${DEX_CERTS}/ca.key" -CAcreateserial \
    -extfile <(echo "subjectAltName=DNS:${DEX_HOST},DNS:dex.dex.svc.cluster.local") \
    -out "${DEX_CERTS}/tls.crt" 2>/dev/null
  chmod a+r "${DEX_CERTS}"/*
fi

# --- kind cluster with oidc flags on the kube-apiserver ---
if ! kind get clusters 2>/dev/null | grep -qFx "${KIND_CLUSTER}"; then
  echo "☸️ Create kind cluster ${KIND_CLUSTER}"
  render kind-config.yaml >"${DEX_CERTS}/kind-config.yaml"
  kind create cluster --name "${KIND_CLUSTER}" --config "${DEX_CERTS}/kind-config.yaml" ${KIND_NODE_IMAGE:+--image "${KIND_NODE_IMAGE}"}
fi

# --- dex ---
echo "🔑 Install dex"
k create namespace dex --dry-run=client -o yaml | k apply -f -
k -n dex create secret generic dex-tls --dry-run=client -o yaml \
  --from-file=tls.crt="${DEX_CERTS}/tls.crt" --from-file=tls.key="${DEX_CERTS}/tls.key" \
  --from-file=ca.crt="${DEX_CERTS}/ca.crt" | k apply -f -
render dex.yaml | k apply -f -
k -n dex rollout status deployment/dex --timeout=180s

# --- pods resolve the issuer host (127.0.0.1 outside the cluster) to the dex service ---
if ! k -n kube-system get configmap coredns -o jsonpath='{.data.Corefile}' | grep -qF "rewrite name ${DEX_HOST} "; then
  echo "🌐 Add CoreDNS rewrite for ${DEX_HOST}"
  k -n kube-system get configmap coredns -o jsonpath='{.data.Corefile}' \
    | sed "s/^\( *\)ready\$/\1ready\n\1rewrite name ${DEX_HOST} dex.dex.svc.cluster.local/" >"${DEX_CERTS}/Corefile"
  k -n kube-system create configmap coredns --from-file=Corefile="${DEX_CERTS}/Corefile" --dry-run=client -o yaml \
    | k apply -f -
  k -n kube-system rollout restart deployment/coredns
  k -n kube-system rollout status deployment/coredns --timeout=180s
fi

# --- oauth2-proxy ---
echo "🚪 Install oauth2-proxy"
render oauth2-proxy.yaml | k apply -f -
k -n dex rollout status deployment/oauth2-proxy --timeout=180s

echo "⏳ Wait for dex on ${DEX_ISSUER}"
timeout 120s bash -c "until curl -s -o /dev/null --fail --noproxy '*' --cacert '${DEX_CERTS}/ca.crt' '${DEX_ISSUER}/.well-known/openid-configuration'; do sleep 2; done"

cat <<EOT

✅ dex is ready
  issuer:        ${DEX_ISSUER}
  users:         alice@example.com (group admins), bob@example.com (group users), password: password
  ID token:      ${DEX_DIR}/token.sh alice
  kubectl:       ${DEX_DIR}/kubectl.sh alice auth whoami
EOT
