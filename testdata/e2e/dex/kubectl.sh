#!/bin/bash
# kubectl as a dex user: kubectl.sh alice|bob <kubectl args>
set -eo pipefail
. "$(dirname "${BASH_SOURCE[0]}")/env.sh"

USER_NAME="${1:?user alice|bob}"
kubectl config set-credentials "dex-${USER_NAME}" --token "$("${DEX_DIR}/token.sh" "${USER_NAME}")" >/dev/null
exec kubectl --context "${KUBE_CONTEXT}" --user "dex-${USER_NAME}" "${@:2}"
