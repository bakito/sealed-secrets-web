#!/bin/bash
# Shared settings of the dex e2e / local development setup (source this file).
DEX_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export KIND_CLUSTER="${KIND_CLUSTER:-e2e}"
# resolves to 127.0.0.1 on the host and on the kind node; rewritten to the dex service inside the cluster
export DEX_HOST="${DEX_HOST:-dex.127.0.0.1.nip.io}"
export DEX_PORT="${DEX_PORT:-5556}"
export DEX_ISSUER="https://${DEX_HOST}:${DEX_PORT}/dex"
export DEX_CLIENT_ID="sealed-secrets-web"
export DEX_CLIENT_SECRET="sealed-secrets-web-secret"
# host ports: sealed-secrets-web directly / behind oauth2-proxy
export APP_PORT="${APP_PORT:-8080}"
export PROXY_PORT="${PROXY_PORT:-4180}"
export BASE_URL="${BASE_URL:-http://localhost:${APP_PORT}}"
export PROXY_URL="${PROXY_URL:-http://localhost:${PROXY_PORT}}"
export DEX_CERTS="${DEX_DIR}/.certs"
export KUBE_CONTEXT="kind-${KIND_CLUSTER}"
