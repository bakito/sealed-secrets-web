[![end-2-end Helm Chart Tests](https://github.com/bakito/sealed-secrets-web/actions/workflows/e2e.yaml/badge.svg)](https://github.com/bakito/sealed-secrets-web/actions/workflows/e2e.yaml)
[![Coverage Status](https://coveralls.io/repos/github/bakito/sealed-secrets-web/badge.svg?branch=main&service=github)](https://coveralls.io/github/bakito/sealed-secrets-web?branch=main)

<div align="center">
  <img src="./assets/logo.png" />
  <br><br>

A web interface for [Sealed Secrets](https://github.com/bitnami/sealed-secrets) by Bitnami.

  <img src="./assets/example1.png" width="100%" />
  <img src="./assets/example2.png" width="100%" />
</div>

**Sealed Secrets Web** is a web interface for [Sealed Secrets](https://github.com/bitnami/sealed-secrets) by
Bitnami. The web interface let you encode, decode the keys in the `data` field of a secret, load existing Sealed Secrets
and create Sealed Secrets. Under the hood it uses Sealed Secrets service API to encrypt your secrets. The web interface
should be installed to your Kubernetes cluster, so your developers do not need access to
your cluster via kubectl.

- **Encode:** Base64 encodes each key in the `stringData` field in a secret.
- **Decode:** Base64 decodes each key in the `data` field in a secret.
- **Secrets:** Returns a list of all Sealed Secrets in all namespaces. With a click on the Sealed Secret the decrypted
  Kubernetes secret is loaded.
- **Seal:** Encrypt a Kubernetes secret and creates the Sealed Secret.
- **Validate:** Validate a Sealed Secret.

## Installation

**sealed-secrets-web** can be installed via our Helm chart:

```sh
helm repo add bakito https://charts.bakito.net
helm repo update

helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web
```

To modify the settings for Sealed Secrets you can modify the arguments for the Docker image with the `--set` flag. For
example you can set a different `controller-name` during the installation with the following command:

```sh
helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web \
  --set sealedSecrets.namespace=sealed-secrets \
  --set sealedSecrets.serviceName=sealed-secrets

```

or if you want to disable ability to load existing secrets, and use the tool purelly to seal new ones you can use:

```sh
helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web \
  --set disableLoadSecrets=true
```

#### Restrict loading of existing secrets to groups

With `disableLoadSecrets=false` everyone who can reach the app can list and read secrets. To limit this to specific
groups while everyone can still seal secrets.

**Setup:** the app does not authenticate anyone. An auth proxy in front of it logs the user in and passes on the
caller's groups, either as a header or inside the token. The app is only reachable through that proxy.

```mermaid
flowchart LR
    U["Browser"] -->|"login (OIDC)"| P["Auth proxy<br/>(oauth2-proxy / ingress)"]
    P -->|"validates token, then forwards<br/>groups header OR token header"| A["sealed-secrets-web"]
    A -->|"allowed group (its namespaces)"| S["Secrets list and read: 200"]
    A -->|"other group / no groups"| D["Secrets list and read: 403"]
    A -->|"everyone"| K["Seal, encode/decode, validate: 200"]
```

**Decision per request** (only `/api/secrets` and `/api/secret/:namespace/:name` are restricted):

```mermaid
flowchart TD
    R["Request"] --> D1{"disableLoadSecrets?"}
    D1 -->|yes| X["403"]
    D1 -->|no| D2{"loadSecretsAllowedGroups set?"}
    D2 -->|no| OK["allowed (everyone)"]
    D2 -->|yes| D3{"groupsTokenHeader set?"}
    D3 -->|yes| T["groups = claim of the token"]
    D3 -->|no| H["groups = groupsHeader value"]
    T --> D4{"any group in the allowed list?"}
    H --> D4
    D4 -->|no| X
    D4 -->|yes| D5{"group limited to namespaces?"}
    D5 -->|no| OK2["allowed (all namespaces)"]
    D5 -->|yes| OK3["allowed, only secrets of those namespaces"]
```

Each allowed group lists the namespaces it may load secrets from; an empty list means all namespaces. If a caller is in
several groups, their namespaces add up.

```yaml
# values.yaml
disableLoadSecrets: false
loadSecretsAllowedGroups:
  platform-admins: []            # all namespaces
  team-foo: [foo, foo-staging]   # only these namespaces
groupsHeader: X-Auth-Request-Groups
```

```sh
helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web -f values.yaml
```

Instead of a groups header you can pass the token itself and let the app read the groups from its claim, so nothing
has to be remapped in the proxy:

```sh
helm upgrade --install sealed-secrets-web bakito/sealed-secrets-web -f values.yaml \
  --set groupsTokenHeader=Authorization \
  --set groupsClaim=groups
```

With oauth2-proxy use `--pass-authorization-header` (ID token in `Authorization: Bearer ...`) or `--pass-access-token`
(`X-Forwarded-Access-Token`, only useful if your access token is a JWT). The claim may be a JSON array or a comma
separated string; nested claims are not supported. When `groupsTokenHeader` is set, `groupsHeader` is ignored.
**The token signature is not verified** by the app; it relies on the proxy having validated it.

The same can be configured with the flags `--load-secrets-allowed-groups=platform-admins,team-foo=foo:foo-staging` (comma separated, namespaces after `=` separated by `:`) and
`--groups-header=X-Auth-Request-Groups` (default `X-Forwarded-Groups`), `--groups-token-header=Authorization` and
`--groups-claim=groups`, or `loadSecretsAllowedGroups` / `groupsHeader` /
`groupsTokenHeader` / `groupsClaim` in the config file. Group names are matched exactly (case-sensitive). Callers outside the groups, or without the header,
get `403` on `/api/secrets` and `/api/secret/:namespace/:name` and do not see the "Secrets" button. Callers of a
namespace-limited group only see the secrets of their namespaces in the list and get `403` for other namespaces.
`disableLoadSecrets=true` still disables loading for everyone.

> **Security:** the groups header (or token) is trusted input. The app does not authenticate anyone. Only use this setting if the
> app is reachable **exclusively** through an auth proxy that overwrites or strips the header on every incoming request (this includes the token header)
> (for example oauth2-proxy with `--set-xauthrequest` and, on ingress-nginx,
> `nginx.ingress.kubernetes.io/auth-response-headers: X-Auth-Request-Groups`). Otherwise any client can send the header
> itself. Also restrict direct access to the pod, e.g. with a NetworkPolicy.

To render templates locally:

```sh
cd chart
helm template . -f values.yaml
```

You can check helm values available at https://github.com/bakito/sealed-secrets-web/blob/main/chart/values.yaml
Also, check available application options
at https://github.com/bakito/sealed-secrets-web/blob/main/pkg/config/types.go#L14-L22

## Api Usage

### Get current certificate

```bash
curl --request GET 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/certificate'
```

### Seal a secret using servers certificate

#### having sealed secret as yaml output

```bash
curl --request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/kubeseal' \
  --header 'Accept: application/yaml' \
  --data-binary '@stringData.yaml'
```

#### having sealed secret as json output

```bash
curl --request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/kubeseal' \
  --header 'Accept: application/json' \
  --data-binary '@stringData.yaml'
```

#### sealing one value with default scope

```bash
curl -request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/raw' \
     --header 'Content-Type: application/json' \
     --data '{ "name": "mysecretname", "namespace": "mysecretnamespace", "value": "value to seal" }'
```

### Validate sealed secret

> **_NOTE:_**  Validate is only available when using cluster internal api (e.g. certURL not set)
> see [bitnami-labs/sealed-secrets](https://github.com/bitnami/sealed-secrets/issues/1208)

```bash
curl --request POST 'https://<SEALED_SECRETS_WEB_BASE_URL>/api/validate' \
  --header 'Accept: application/yaml' \
  --data-binary '@stringData.yaml'
```

## Development

For development, we are using a local Kubernetes cluster using kind. The script creates the cluster with
[dex](https://dexidp.io) as OIDC authentication provider, installs **Sealed Secrets** using Helm, builds
**Sealed Secrets Web** from your working tree and installs it behind an
[oauth2-proxy](https://oauth2-proxy.github.io/oauth2-proxy/). Run it again to rebuild and redeploy:

```sh
./run-local.sh
```

- http://localhost:4180 Sealed Secrets Web with dex login
- http://localhost:8080 Sealed Secrets Web directly, without proxy / login

| User                | Password   | Group    | Cluster (RBAC) | Sealed Secrets Web                  |
|---------------------|------------|----------|----------------|-------------------------------------|
| `alice@example.com` | `password` | `admins` | cluster-admin  | load secrets of all namespaces      |
| `bob@example.com`   | `password` | `users`  | view, edit in namespace `bobs-domain` | load secrets of namespace `bobs-domain` |

- `./testdata/e2e/dex/kubectl.sh alice auth whoami` runs kubectl as a dex user
- `./testdata/e2e/dex/token.sh bob` prints an ID token, e.g. for `curl -H "Authorization: Bearer ..."`
- `./testdata/e2e/runTestDex.sh` runs the e2e tests against the setup

The issuer `https://dex.127.0.0.1.nip.io:5556/dex` needs a DNS resolver that answers `nip.io` names with `127.0.0.1`
(some routers block this as DNS rebinding).

### Cleanup

```bash
./cleanup-local.sh
```

This deletes the kind cluster `e2e` (dex, oauth2-proxy, sealed-secrets and sealed-secrets-web run inside it), the
generated certificates in `testdata/e2e/dex/.certs` and the kubeconfig users created by `kubectl.sh`. The `kind-e2e`
context is removed with the cluster; switch back to your previous one with `kubectl config use-context <name>`.

## Traefik

This section is about using sealed-secrets-web with Traefik ingress controller.

Traefik does not by default strip the path when forwarding to application. If your path is `localhost/seal`, then your route will be parsed by Traefik and your application will be accessed at `/seal`, not `/`.

To configure Traefik correctly, apply the following resource:

```bash
$ cat << EOF > traefik-strip-prefix-middleware.yaml
apiVersion: traefik.containo.us/v1alpha1
kind: Middleware
metadata:
  name: strip-prefix
  namespace: kube-system # can be anything, but needs ingress.metadata.annotations spec: traefik.ingress.kubernetes.io/router.middlewares: namespace-strip-prefix@kubernetescrd
spec:
  stripPrefixRegex:
    regex:
    - ^/[^/]+
EOF

$ kubectl apply -f traefik-strip-prefix-middleware.yaml
```

Next, in your `values.yaml`, adapt the following to your host:

```yaml
ingress:
  enabled: true
  className: traefik
  hosts:
  - host: your.host
    paths:
    - path: /seal
      pathType: ImplementationSpecific
  annotations:
    traefik.ingress.kubernetes.io/router.middlewares: kube-system-strip-prefix@kubernetescrd

sealedSecrets:
  certURL: https://your.host/v1/cert.pem

webLogs: true
webContext: /seal
```
