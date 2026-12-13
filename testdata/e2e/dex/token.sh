#!/bin/bash
# Prints an ID token of a dex user: token.sh alice|bob [password]
set -eo pipefail
. "$(dirname "${BASH_SOURCE[0]}")/env.sh"

USER_NAME="${1:?user alice|bob}"
curl -s --show-error --fail --noproxy '*' --cacert "${DEX_CERTS}/ca.crt" \
  -u "${DEX_CLIENT_ID}:${DEX_CLIENT_SECRET}" \
  --data-urlencode grant_type=password \
  --data-urlencode "scope=openid email profile groups" \
  --data-urlencode "username=${USER_NAME}@example.com" \
  --data-urlencode "password=${2:-password}" \
  "${DEX_ISSUER}/token" | jq -r -e .id_token
