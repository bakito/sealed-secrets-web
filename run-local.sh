#!/bin/bash
# Local development: kind cluster with dex as OIDC provider, sealed-secrets and sealed-secrets-web (built from the
# working tree) behind oauth2-proxy. Run again to rebuild and redeploy; remove everything with
# ./cleanup-local.sh
# DEX_VALUES=values-user-token.yaml loads secrets with the token of the user instead of the group restriction.
set -eo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"
. testdata/e2e/dex/env.sh

# kind cluster, dex and oauth2-proxy
./testdata/e2e/dex/setup.sh
kubectl config use-context "${KUBE_CONTEXT}"

echo "🖼 Build and load image"
docker build -f Dockerfile --build-arg VERSION=e2e-tests -t sealed-secrets-web:e2e .
kind load docker-image sealed-secrets-web:e2e --name "${KIND_CLUSTER}"

# install sealed secrets
helm repo add sealed-secrets https://bitnami.github.io/sealed-secrets
helm upgrade --install sealed-secrets sealed-secrets/sealed-secrets \
  --namespace sealed-secrets \
  --create-namespace --wait

# install sealed secrets web and restart it to pick up a rebuilt image
./testdata/e2e/installSealedSecretsWebChart.sh "${1:-yaml}" "" -f "testdata/e2e/dex/${DEX_VALUES:-values.yaml}"
kubectl -n sealed-secrets-web rollout restart deployment/sealed-secrets-web
kubectl -n sealed-secrets-web rollout status deployment/sealed-secrets-web
# the NodePort needs a moment to switch to the new pod
timeout 60s bash -c "until [[ \"\$(curl -s --noproxy '*' ${BASE_URL}/_health)\" == OK ]]; do sleep 1; done"

cat <<EOT

✅ sealed-secrets-web with dex login: ${PROXY_URL}   (without proxy: ${BASE_URL})
  alice@example.com / password  group admins: loads secrets of all namespaces, cluster-admin
  bob@example.com   / password  group users:  loads secrets of namespace bobs-domain, edit in bobs-domain, view elsewhere
  tests:   ./testdata/e2e/runTestDex.sh$([ "${DEX_VALUES}" != values-user-token.yaml ] || echo " user-token")
  cleanup: ./cleanup-local.sh
EOT
