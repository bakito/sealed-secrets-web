#!/bin/bash
# Removes the local dex environment: kind cluster, generated certificates and the kubeconfig users of kubectl.sh.
set -eo pipefail
. "$(dirname "${BASH_SOURCE[0]}")/testdata/e2e/dex/env.sh"

if kind get clusters 2>/dev/null | grep -qFx "${KIND_CLUSTER}"; then
  echo "☸️ Delete kind cluster ${KIND_CLUSTER}"
  kind delete cluster --name "${KIND_CLUSTER}"
fi

# the kube-apiserver only trusts the CA it was created with, so the certificates go with the cluster
echo "🔏 Delete dex certificates"
rm -rf "${DEX_CERTS}"

for u in alice bob; do
  kubectl config delete-user "dex-${u}" >/dev/null 2>&1 || true
done

echo "✅ dex environment removed"
